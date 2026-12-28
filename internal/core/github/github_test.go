package github

import (
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/shared/adminapi"
)

type githubTransport func(*http.Request) (*http.Response, error)

// RoundTrip 由测试直接检查每一跳的请求头。
func (f githubTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// TestGitHubTokenRequestBoundary 检查官方 API、镜像、归档和重定向的凭据边界。
func TestGitHubTokenRequestBoundary(t *testing.T) {
	configuration, err := settings.Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := configuration.Update(func(doc *settings.Document) error { return doc.Set([]string{"github_token"}, "test-token") }); err != nil {
		t.Fatal(err)
	}
	var sent []string
	client := &http.Client{Transport: githubTransport(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Authorization") != "" {
			if r.Header.Get("Authorization") != "Bearer test-token" {
				t.Error("unexpected authorization scheme or token")
			}
			sent = append(sent, r.URL.String())
		}
		res := &http.Response{Request: r, StatusCode: http.StatusOK, Body: http.NoBody, Header: make(http.Header)}
		if r.URL.Path == "/redirect" {
			res.StatusCode = http.StatusFound
			res.Header.Set("Location", "https://sub.api.github.com/next")
		}
		return res, nil
	})}
	service := New(configuration, client, "", nil, nil, new(sync.WaitGroup))
	api, _, err := service.Endpoints(adminapi.InstallRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for _, address := range []string{api + "/redirect", "https://api.github.com:443/ok", "https://api.github.com:8443/other", "https://mirror.example/api"} {
		if _, _, err := service.ReadAPI(t.Context(), address, "application/vnd.github+json"); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := service.ReadAPI(t.Context(), "http://api.github.com/insecure", "application/vnd.github+json"); err == nil {
		t.Fatal("insecure API request accepted")
	}
	custom := "https://mirror.example"
	mirror, _, err := service.Endpoints(adminapi.InstallRequest{GitHubAPIBase: &custom})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.ReadAPI(t.Context(), mirror, "application/vnd.github+json"); err != nil {
		t.Fatal(err)
	}
	if err := configuration.Update(func(doc *settings.Document) error {
		return doc.Set([]string{"github_api_base"}, "https://api.github.com")
	}); err != nil {
		t.Fatal(err)
	}
	configured, _, err := service.Endpoints(adminapi.InstallRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.ReadAPI(t.Context(), configured+"/explicit", "application/vnd.github+json"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.CopyArchive(t.Context(), "", "https://api.github.com/example/repo/archive/v1.tar.gz", io.Discard, 100); err != nil {
		t.Fatal(err)
	}
	if strings.Join(sent, ",") != "https://api.github.com/redirect,https://api.github.com:443/ok,https://api.github.com/explicit" {
		t.Fatalf("authenticated requests: %v", sent)
	}
}
