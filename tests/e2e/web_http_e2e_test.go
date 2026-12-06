//go:build unix

package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/componentresources"
	"github.com/AlonaBot/AlonaBot/internal/core/adminauth"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
)

// TestWebHTTPRouteContract 通过真实 Core 和插件进程验证 HTTP 登记、认证、请求 trailer 和取消。
func TestWebHTTPRouteContract(t *testing.T) {
	// 1. 安装使用 sdk/web 的独立插件，在受控管理源上开放 Core。
	const id = "web-contract"
	const origin = "http://core.test:7650"
	fixture := t.TempDir()
	source, executable := filepath.Join(fixture, "main.go"), filepath.Join(fixture, "component")
	if err := os.WriteFile(source, []byte(webHTTPFixtureSource), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := buildResourceFixture(executable, source, componentresources.Resources{}, nil); err != nil {
		t.Fatal(err)
	}
	archive, err := writeTestPackage(fixture, id, "plugin", "", "github.com/example/web-contract", "1.0.0", executable, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, settings.FileName), []byte(`{"base_url":"`+origin+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	c := startEmptyCore(t, dir)
	c.management(t, dir, "", "install", archive, "--yes")
	c.management(t, dir, "", "enable", id)
	c.waitActivation(id)
	component := "/plugins/" + id
	client := &http.Client{Timeout: 5 * time.Second}
	request := func(ctx context.Context, method, path, body string, headers http.Header, cookie *http.Cookie) *http.Response {
		t.Helper()
		r, err := http.NewRequestWithContext(ctx, method, "http://"+c.address()+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		r.Host = "core.test"
		if headers != nil {
			r.Header = headers.Clone()
		}
		if cookie != nil {
			r.AddCookie(cookie)
		}
		response, err := client.Do(r)
		if err != nil {
			t.Fatalf("%s %s: %v\n%s", method, path, err, c.log())
		}
		return response
	}
	send := func(method, path, body string, headers http.Header, cookie *http.Cookie, want int) (*http.Response, string) {
		t.Helper()
		response := request(t.Context(), method, path, body, headers, cookie)
		content, readErr := io.ReadAll(response.Body)
		if err := errors.Join(readErr, response.Body.Close()); err != nil {
			t.Fatal(err)
		}
		if response.StatusCode != want {
			t.Fatalf("%s %s: status %d, want %d: %s\n%s", method, path, response.StatusCode, want, content, c.log())
		}
		return response, string(content)
	}

	// 2. 验证匿名读取、根组件下的子插件路由及最长匹配。
	for _, item := range []struct {
		method, path, body string
		status             int
	}{
		{http.MethodGet, "/private", "", http.StatusUnauthorized},
		{http.MethodGet, "/sub", "sub", http.StatusOK},
		{http.MethodGet, "/child/sub", "", http.StatusNotFound},
		{http.MethodGet, "/asset", "asset", http.StatusOK},
		{http.MethodHead, "/asset", "", http.StatusOK},
		{http.MethodPost, "/asset", "", http.StatusMethodNotAllowed},
		{http.MethodGet, "/files/other", "prefix", http.StatusOK},
		{http.MethodGet, "/files/nested/other", "nested", http.StatusOK},
		{http.MethodGet, "/files/nested/item?view=full", "/files/nested/item?view=full", http.StatusOK},
	} {
		response, body := send(item.method, component+item.path, "", nil, nil, item.status)
		if item.status == http.StatusOK && body != item.body {
			t.Errorf("%s %s: body %q, want %q", item.method, item.path, body, item.body)
		}
		if item.method == http.MethodHead && response.Header.Get("X-Fixture-Route") != "head" {
			t.Error("HEAD did not reach its own handler")
		}
	}

	// 3. 经真实管理登录取得会话，分别验证 Cookie 的两个写入门禁和独立 Bearer。
	raw, err := os.ReadFile(filepath.Join(dir, adminauth.FirstTokenFile))
	if err != nil {
		t.Fatal(err)
	}
	token := strings.TrimSpace(string(raw))
	input, err := json.Marshal(map[string]string{"token": token})
	if err != nil {
		t.Fatal(err)
	}
	loginResponse, loginBody := send(http.MethodPost, "/api/auth/login", string(input), http.Header{"Content-Type": {"application/json"}, "Origin": {origin}}, nil, http.StatusOK)
	var login struct {
		CSRFToken string `json:"csrf_token"`
	}
	if err := json.Unmarshal([]byte(loginBody), &login); err != nil {
		t.Fatal(err)
	}
	cookies := loginResponse.Cookies()
	if len(cookies) != 1 || login.CSRFToken == "" {
		t.Fatal("login did not return a session cookie and CSRF token")
	}
	private := component + "/private"
	send(http.MethodGet, private, "", nil, cookies[0], http.StatusNoContent)
	send(http.MethodPost, private, "", http.Header{"Origin": {origin}}, cookies[0], http.StatusUnauthorized)
	send(http.MethodPost, private, "", http.Header{"Origin": {origin}, "X-Alonabot-CSRF": {"invalid"}}, cookies[0], http.StatusUnauthorized)
	send(http.MethodPost, private, "", http.Header{"Origin": {"http://core.test:7651"}, "X-Alonabot-CSRF": {login.CSRFToken}}, cookies[0], http.StatusUnauthorized)
	send(http.MethodPost, private, "", http.Header{"Origin": {origin}, "X-Alonabot-CSRF": {login.CSRFToken}}, cookies[0], http.StatusNoContent)
	send(http.MethodPost, private, "", http.Header{"Authorization": {"Bearer invalid"}}, nil, http.StatusUnauthorized)
	send(http.MethodPost, private, "", http.Header{"Authorization": {"Bearer " + token}}, nil, http.StatusNoContent)

	// 4. 通过分块请求验证插件在正文末尾收到业务 trailer，且 Core 凭证已被过滤。
	const trailerBody, trailerValue = "request body", "complete"
	chunked, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://"+c.address()+component+"/trailer", strings.NewReader(trailerBody))
	if err != nil {
		t.Fatal(err)
	}
	chunked.Host = "core.test"
	chunked.Header.Set("Authorization", "Bearer "+token)
	chunked.ContentLength = -1
	chunked.Trailer = http.Header{"X-Fixture-Trailer": {trailerValue}, "Cookie": {"session=filtered"}}
	response, err := client.Do(chunked)
	if err != nil {
		t.Fatal(err)
	}
	content, readErr := io.ReadAll(response.Body)
	if err := errors.Join(readErr, response.Body.Close()); err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK || string(content) != trailerBody+"\n"+trailerValue {
		t.Fatalf("chunked request: status %d, body %q\n%s", response.StatusCode, content, c.log())
	}

	// 5. 读完第一段后确认组件仍在等待，再取消请求并查询组件侧的 context 结果。
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stream := request(ctx, http.MethodGet, component+"/stream", "", nil, nil)
	defer func() {
		if err := stream.Body.Close(); err != nil {
			t.Errorf("close stream response: %v", err)
		}
	}()
	if stream.StatusCode != http.StatusOK {
		t.Fatalf("stream status = %d", stream.StatusCode)
	}
	const first = "first\n"
	chunk := make([]byte, len(first))
	if _, err := io.ReadFull(stream.Body, chunk); err != nil || string(chunk) != first {
		t.Fatalf("first stream chunk = %q, read error = %v", chunk, err)
	}
	result := component + "/stream-result"
	send(http.MethodGet, result+"?phase=before-cancel", "", nil, nil, http.StatusNoContent)
	cancel()
	_, observed := send(http.MethodGet, result, "", nil, nil, http.StatusOK)
	if observed != context.Canceled.Error() {
		t.Fatalf("component context ended with %q, want %q", observed, context.Canceled)
	}
	stopTestCore(t, c)
}

const webHTTPFixtureSource = `package main

import (
	"io"
	"net/http"

	"github.com/AlonaBot/AlonaBot/sdk"
	"github.com/AlonaBot/AlonaBot/sdk/web"
)

// init 绑定独立测试程序的生成资源。

// main 登记用于真实代理联验的私有、静态和流式路由。
func main() {
	p := sdk.NewPlugin()
	private := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if web.AdminGrant(r) == "" {
			http.Error(w, "missing admin grant", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	web.Register(p, web.Route{Method: http.MethodGet, Path: "/private", Handler: private})
	web.Register(p, web.Route{Method: http.MethodPost, Path: "/private", Handler: private})

	web.Register(p.Sub("child"), web.Route{Method: http.MethodGet, Path: "/sub", Handler: text("sub"), Auth: web.AuthStatic})
	web.Register(p, web.Route{Method: http.MethodGet, Path: "/asset", Handler: text("asset"), Auth: web.AuthStatic})
	web.Register(p, web.Route{Method: http.MethodHead, Path: "/asset", Auth: web.AuthStatic, Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Fixture-Route", "head")
	})})
	web.Register(p, web.Route{Method: http.MethodGet, Path: "/files/", Handler: text("prefix"), Auth: web.AuthStatic})
	web.Register(p, web.Route{Method: http.MethodGet, Path: "/files/nested/", Handler: text("nested"), Auth: web.AuthStatic})
	web.Register(p, web.Route{Method: http.MethodGet, Path: "/files/nested/item", Auth: web.AuthStatic, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, r.URL.RequestURI())
	})})
	web.Register(p, web.Route{Method: http.MethodPost, Path: "/trailer", Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if _, exists := r.Trailer["Cookie"]; exists {
			http.Error(w, "unexpected credential trailer", http.StatusBadRequest)
			return
		}
		io.WriteString(w, string(body)+"\n"+r.Trailer.Get("X-Fixture-Trailer"))
	})})

	result := make(chan error, 1)
	web.Register(p, web.Route{Method: http.MethodGet, Path: "/stream", Auth: web.AuthStatic, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		if _, err := io.WriteString(w, "first\n"); err != nil {
			return
		}
		if err := http.NewResponseController(w).Flush(); err != nil {
			return
		}
		<-r.Context().Done()
		result <- r.Context().Err()
	})})
	web.Register(p, web.Route{Method: http.MethodGet, Path: "/stream-result", Auth: web.AuthStatic, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("phase") == "before-cancel" {
			select {
			case err := <-result:
				http.Error(w, err.Error(), http.StatusConflict)
			default:
				w.WriteHeader(http.StatusNoContent)
			}
			return
		}

		select {
		case err := <-result:
			io.WriteString(w, err.Error())
		case <-r.Context().Done():
		}
	})})
	if err := sdk.Run(p); err != nil {
		panic(err)
	}
}

// text 返回写入固定响应体的 Handler。
func text(body string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, body) })
}
`
