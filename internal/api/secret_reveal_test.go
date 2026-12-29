package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/api/configuration"
	"github.com/AlonaBot/AlonaBot/internal/core/auth"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/shared/httpapi"
)

// TestSecretRevealSession 验证读取秘密需要有效管理会话、同源请求和 CSRF，成功响应禁止缓存。
func TestSecretRevealSession(t *testing.T) {
	// 1. 在独立状态库中登录，取得真实的管理 Cookie 和 CSRF。
	dir := t.TempDir()
	store, err := state.Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	}()
	token, err := auth.InitToken(t.Context(), store.Admin, dir)
	if err != nil {
		t.Fatal(err)
	}
	file, err := settings.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	const source = "${TEST_REVEAL}"
	t.Setenv("TEST_REVEAL", t.Name())
	if err := file.Update(func(doc *settings.Document) error {
		return doc.Set([]string{"github_token"}, source)
	}); err != nil {
		t.Fatal(err)
	}
	origin := file.Settings().BaseURL
	base, err := url.Parse(origin)
	if err != nil {
		t.Fatal(err)
	}
	authentication := auth.New(store.Admin, time.Now, base, dir)
	mux := http.NewServeMux()
	authentication.Routes(mux)
	routes := Routes{Configuration: &configuration.HTTPHandler{Settings: file}}
	mux.Handle(httpapi.Prefix+"/", routes.Handler(authentication))
	login := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"token":"`+token+`"}`))
	login.Header.Set("Content-Type", "application/json")
	login.Header.Set("Origin", origin)
	result := httptest.NewRecorder()
	mux.ServeHTTP(result, login)
	var session struct {
		CSRF string `json:"csrf_token"`
	}
	cookies := result.Result().Cookies()
	if result.Code != http.StatusOK || len(cookies) != 1 || json.Unmarshal(result.Body.Bytes(), &session) != nil || session.CSRF == "" {
		t.Fatal("admin login failed")
	}

	// 2. 仅在管理认证完整时允许用空请求体读原文，错误响应也不得泄漏值。
	for _, test := range []struct {
		cookie       bool
		origin, csrf string
		status       int
	}{
		{false, origin, session.CSRF, http.StatusUnauthorized},
		{true, "https://other.invalid", session.CSRF, http.StatusUnauthorized},
		{true, origin, "", http.StatusUnauthorized},
		{true, origin, session.CSRF, http.StatusOK},
	} {
		request := httptest.NewRequest(http.MethodPost, httpapi.Prefix+"/core/github/token/reveal", nil)
		if test.cookie {
			request.AddCookie(cookies[0])
		}
		request.Header.Set("Origin", test.origin)
		request.Header.Set("X-Alonabot-CSRF", test.csrf)
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, request)
		if response.Code != test.status {
			t.Fatalf("reveal status %d, want %d", response.Code, test.status)
		}
		if test.status == http.StatusOK {
			var body struct {
				Value string `json:"value"`
			}
			if response.Header().Get("Cache-Control") != "no-store" || json.Unmarshal(response.Body.Bytes(), &body) != nil || body.Value != source {
				t.Fatal("expected the stored source in an uncacheable response")
			}
		} else if strings.Contains(response.Body.String(), source) || strings.Contains(response.Body.String(), t.Name()) {
			t.Fatal("secret in rejected response")
		}
	}
}
