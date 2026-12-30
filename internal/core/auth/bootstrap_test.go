package auth_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/core/auth"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
)

// TestLocalBootstrap 验证真实 SQLite、文件和管理会话跨领取、确认、重启、轮换的共同生命周期。
func TestLocalBootstrap(t *testing.T) {
	dir := t.TempDir()
	st, err := state.Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := st.Close(); err != nil {
			t.Error(err)
		}
	}()
	token, err := auth.InitToken(t.Context(), st.Admin, dir)
	if err != nil {
		t.Fatal(err)
	}
	base, _ := url.Parse("http://localhost:7650")
	var mux *http.ServeMux
	rebuild := func() { mux = http.NewServeMux(); auth.New(st.Admin, time.Now, base, dir).Routes(mux) }
	rebuild()
	call := func(path string, cookie *http.Cookie, csrf, remote, host, origin, forwarded string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest("POST", "http://localhost:7650"+path, nil)
		req.RemoteAddr = remote
		req.Host = host
		req.Header.Set("Origin", origin)
		req.Header.Set("X-Alonabot-CSRF", csrf)
		if cookie != nil {
			req.AddCookie(cookie)
		}
		if forwarded != "" {
			req.Header.Set("Forwarded", forwarded)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		return w
	}
	claim := func() *httptest.ResponseRecorder {
		return call("/api/auth/bootstrap", nil, "", "127.0.0.1:1234", base.Host, base.String(), "")
	}
	for _, c := range []struct{ remote, host, origin, forwarded string }{
		{"192.0.2.1:42", base.Host, base.String(), ""}, {"127.0.0.1:42", "evil.test", base.String(), ""},
		{"127.0.0.1:42", base.Host, "http://evil.test", ""}, {"127.0.0.1:42", base.Host, base.String(), "for=127.0.0.1"},
	} {
		if w := call("/api/auth/bootstrap", nil, "", c.remote, c.host, c.origin, c.forwarded); w.Code != 403 {
			t.Fatalf("unsafe claim: %d %s", w.Code, w.Body.String())
		}
	}
	w := claim()
	if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("claim: %d %s", w.Code, w.Body.String())
	}
	var body struct {
		Token string `json:"token"`
		CSRF  string `json:"csrf_token"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Token != token || body.CSRF == "" {
		t.Fatal("claim did not deliver current credential and CSRF")
	}
	cookie := w.Result().Cookies()[0]
	if w := claim(); w.Code != 200 {
		t.Fatalf("unconfirmed refresh: %d", w.Code)
	}
	if w := call("/api/auth/bootstrap/confirm", cookie, "wrong", "127.0.0.1:42", base.Host, base.String(), ""); w.Code != 403 {
		t.Fatal("confirmation accepted invalid CSRF")
	}
	if w := call("/api/auth/bootstrap/confirm", cookie, body.CSRF, "127.0.0.1:42", base.Host, "http://evil.test", ""); w.Code != 403 {
		t.Fatalf("confirmation accepted foreign Origin: %d", w.Code)
	}
	confirm := func() *httptest.ResponseRecorder {
		return call("/api/auth/bootstrap/confirm", cookie, body.CSRF, "127.0.0.1:42", base.Host, base.String(), "")
	}
	// 确认文件写入故障保留待确认状态和已领取 token。
	if err := os.Mkdir(filepath.Join(dir, "admin_token.confirmed"), 0700); err != nil {
		t.Fatal(err)
	}
	if w := confirm(); w.Code != 500 {
		t.Fatalf("confirmation write failure: %d", w.Code)
	}
	if err := os.Remove(filepath.Join(dir, "admin_token.confirmed")); err != nil {
		t.Fatal(err)
	}
	if w := confirm(); w.Code != 204 {
		t.Fatalf("confirm: %d %s", w.Code, w.Body.String())
	}
	rebuild()
	if w := claim(); w.Code != 409 {
		t.Fatalf("confirmed restart: %d", w.Code)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "admin_token"))
	if err != nil || strings.TrimSpace(string(raw)) != token {
		t.Fatalf("persisted token: %v", err)
	}
	rotated, err := auth.ResetToken(t.Context(), st.Admin, dir)
	if err != nil {
		t.Fatal(err)
	}
	if rotated == token {
		t.Fatal("reset reused token")
	}
	if w := claim(); w.Code != 200 {
		t.Fatalf("reset did not reopen claim: %d", w.Code)
	}
	if w := confirm(); w.Code != 403 {
		t.Fatalf("old session confirmed rotated token: %d", w.Code)
	}
	// 在线轮换复用同一持久化入口，文件失败保留当前凭据，成功后撤销会话。
	rotate := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", base.String()+"/api/auth/token/rotate", strings.NewReader(`{"token":"`+rotated+`"}`))
		req.Header.Set("Authorization", "Bearer "+rotated)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		return w
	}
	name := filepath.Join(dir, "admin_token")
	if err := os.Rename(name, name+".test-backup"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(name, 0700); err != nil {
		t.Fatal(err)
	}
	if w := rotate(); w.Code != 500 {
		t.Fatalf("rotation accepted invalid file: %d", w.Code)
	}
	if err := os.Remove(name); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(name+".test-backup", name); err != nil {
		t.Fatal(err)
	}
	if w := rotate(); w.Code != 200 {
		t.Fatalf("rotation failed after file repair: %d %s", w.Code, w.Body.String())
	}
	if w := claim(); w.Code != 200 {
		t.Fatalf("rotation did not reopen claim: %d", w.Code)
	}

}

// TestConfigureFirstAdminCredential 验证首次配置可替换管理凭据并续签当前浏览器会话。
func TestConfigureFirstAdminCredential(t *testing.T) {
	dir := t.TempDir()
	st, err := state.Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := st.Close(); err != nil {
			t.Error(err)
		}
	}()
	oldToken, err := auth.InitToken(t.Context(), st.Admin, dir)
	if err != nil {
		t.Fatal(err)
	}
	base, _ := url.Parse("http://localhost:7650")
	mux := http.NewServeMux()
	auth.New(st.Admin, time.Now, base, dir).Routes(mux)

	claim := httptest.NewRequest(http.MethodPost, base.String()+"/api/auth/bootstrap", nil)
	claim.RemoteAddr = "127.0.0.1:1234"
	claim.Host = base.Host
	claim.Header.Set("Origin", base.String())
	claimed := httptest.NewRecorder()
	mux.ServeHTTP(claimed, claim)
	if claimed.Code != http.StatusOK {
		t.Fatalf("claim: %d %s", claimed.Code, claimed.Body.String())
	}
	cookies := claimed.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("claim cookies: %d", len(cookies))
	}
	var claimBody struct {
		CSRF string `json:"csrf_token"`
	}
	if err := json.Unmarshal(claimed.Body.Bytes(), &claimBody); err != nil {
		t.Fatal(err)
	}

	configure := func(body string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodPost, base.String()+"/api/auth/bootstrap/configure", strings.NewReader(body))
		request.AddCookie(cookies[0])
		request.Header.Set("Origin", base.String())
		request.Header.Set("X-Alonabot-CSRF", claimBody.CSRF)
		request.Header.Set("Content-Type", "application/json")
		result := httptest.NewRecorder()
		mux.ServeHTTP(result, request)
		return result
	}
	for _, body := range []string{`{}`, `{"token":" "}`, `{"token":"x"}`, `{"token":"x","confirmation":"y"}`} {
		if result := configure(body); result.Code != http.StatusBadRequest {
			t.Fatalf("invalid configuration: %d", result.Code)
		}
	}
	newToken := "x"
	configured := configure(`{"token":"x","confirmation":"x"}`)
	if configured.Code != http.StatusOK || len(configured.Result().Cookies()) != 1 {
		t.Fatalf("configure: %d %s", configured.Code, configured.Body.String())
	}
	for cookie, want := range map[*http.Cookie]int{cookies[0]: http.StatusUnauthorized, configured.Result().Cookies()[0]: http.StatusOK} {
		request := httptest.NewRequest(http.MethodGet, base.String()+"/api/auth/session", nil)
		request.AddCookie(cookie)
		result := httptest.NewRecorder()
		mux.ServeHTTP(result, request)
		if result.Code != want {
			t.Fatalf("session: got %d, want %d", result.Code, want)
		}
	}
	credential, err := st.Admin.Credential(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if credential.FirstConfigPending {
		t.Fatal("first configuration remained pending")
	}
	persisted, err := os.ReadFile(filepath.Join(dir, auth.FirstTokenFile))
	if err != nil || strings.TrimSpace(string(persisted)) != newToken {
		t.Fatalf("persisted token: %v", err)
	}

	oldLogin := httptest.NewRequest(http.MethodPost, base.String()+"/api/auth/login", strings.NewReader(`{"token":"`+oldToken+`"}`))
	oldLogin.Header.Set("Origin", base.String())
	oldLogin.Header.Set("Content-Type", "application/json")
	oldResult := httptest.NewRecorder()
	mux.ServeHTTP(oldResult, oldLogin)
	if oldResult.Code != http.StatusUnauthorized {
		t.Fatalf("old token login: %d", oldResult.Code)
	}

	newLogin := httptest.NewRequest(http.MethodPost, base.String()+"/api/auth/login", strings.NewReader(`{"token":"`+newToken+`"}`))
	newLogin.Header.Set("Origin", base.String())
	newLogin.Header.Set("Content-Type", "application/json")
	newResult := httptest.NewRecorder()
	mux.ServeHTTP(newResult, newLogin)
	if newResult.Code != http.StatusOK {
		t.Fatalf("new token login: %d %s", newResult.Code, newResult.Body.String())
	}

	// 设置页自定义轮换须再次核验当前令牌，且不向本机重新开放领取。
	rotate := func(body string) int {
		req := httptest.NewRequest(http.MethodPost, base.String()+"/api/auth/token/rotate", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+newToken)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		return w.Code
	}
	if got := rotate(`{"token":"wrong","new_token":"y","confirmation":"y"}`); got != http.StatusForbidden {
		t.Fatalf("wrong current token: %d", got)
	}
	for _, body := range []string{`{"token":"x","new_token":"y"}`, `{"token":"x","new_token":" ","confirmation":" "}`, `{"token":"x","new_token":"y","confirmation":"z"}`} {
		if got := rotate(body); got != http.StatusBadRequest {
			t.Fatalf("invalid rotation: %d", got)
		}
	}
	if got := rotate(`{"token":"x","new_token":"y","confirmation":"y"}`); got != http.StatusNoContent {
		t.Fatalf("custom rotation: %d", got)
	}
	after := httptest.NewRecorder()
	mux.ServeHTTP(after, claim)
	if after.Code != http.StatusConflict {
		t.Fatalf("claim after custom rotation: %d", after.Code)
	}
}
