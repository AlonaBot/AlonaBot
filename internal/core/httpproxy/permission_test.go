package httpproxy

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/auth"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
)

// TestHTTPAdmission 验证休眠路由准入、请求期凭证与双向头过滤。
func TestHTTPAdmission(t *testing.T) {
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
	secret, err := auth.InitToken(t.Context(), st.Admin, dir)
	if err != nil {
		t.Fatal(err)
	}
	authentication := auth.New(st.Admin, time.Now, &url.URL{Scheme: "http", Host: "localhost"}, dir)
	leaf := func(v pb.RequestPermission) *pb.Permission {
		return &pb.Permission{Node: &pb.Permission_Request{Request: v}}
	}
	own, ui, check := leaf(pb.RequestPermission_REQUEST_PERMISSION_OWN_PAGE), leaf(pb.RequestPermission_REQUEST_PERMISSION_WEB_UI), leaf(pb.RequestPermission_REQUEST_PERMISSION_CHECK)
	anyone := &pb.Permission{Node: &pb.Permission_Anyone{Anyone: true}}
	either := &pb.Permission{Node: &pb.Permission_Any{Any: &pb.PermissionGroup{Children: []*pb.Permission{own, check}}}}
	both := &pb.Permission{Node: &pb.Permission_All{All: &pb.PermissionGroup{Children: []*pb.Permission{ui, check}}}}
	for _, tc := range []struct {
		name         string
		tree         *pb.Permission
		login, grant bool
		source, mode string
		status       int // Core 拒绝的状态码，零表示应到达上游。
	}{
		{"forged page", own, false, false, "demo", "", 401},
		{"other page", own, true, false, "other", "", 403},
		{"own page", own, true, true, "demo", "", 0},
		{"webui", ui, true, true, "other", "", 0},
		{"anonymous", ui, false, false, "", "", 401},
		{"public", anyone, true, false, "demo", "", 0},
		{"check", check, true, false, "demo", "own", 0},
		{"page or check", either, true, true, "demo", "", 0},
		{"other or check", either, true, false, "other", "webui", 0},
		{"external check", either, false, false, "demo", "external", 0},
		{"login and check", both, true, true, "", "webui", 0},
		{"missing login", both, false, false, "", "", 401},
		{"changed during wake", anyone, false, false, "", "", 503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			proxy := New(authentication)
			proxy.AdminGrants = new(auth.PageGrants)
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if _, err := io.ReadAll(r.Body); err != nil {
					t.Error(err)
				}
				if r.Header.Get(wire.HeaderRequestCheck) != tc.mode || proxy.AdminGrants.Check(r.Header.Get(wire.HeaderAdminGrant), "demo", "g") != tc.grant {
					t.Error("unexpected check mode or grant")
				}
				var want []string
				if tc.mode != "" {
					want = []string{"Bearer platform"}
				}
				if !slices.Equal(r.Header.Values("Authorization"), want) || r.Header.Get("Cookie") != "" || r.Header.Get("Proxy-Authorization") != "" || r.Header.Get("X-Alonabot-Forged") != "" || r.Header.Get(wire.HeaderPageComponent) != "" || r.Trailer.Get("Authorization") != "" || r.Trailer.Get("X-Alonabot-Forged") != "" || r.Trailer.Get("X-End") != "ok" {
					t.Error("unexpected forwarded credentials or trailers")
				}
				w.Header().Set("Access-Control-Allow-Origin", "*")
				w.Header().Set(wire.HeaderAuthFailure, "1")
				w.Header().Set("Trailer", "Access-Control-Allow-Headers, X-End")
				w.WriteHeader(401)
				_, _ = io.WriteString(w, "plugin")
				w.Header().Set("Access-Control-Allow-Headers", "*")
				w.Header().Set("X-End", "ok")
			}))
			defer upstream.Close()
			endpoint := &pb.HttpListener{Host: "127.0.0.1", Port: uint32(upstream.Listener.Addr().(*net.TCPAddr).Port)}
			routes := []*pb.RouteDescriptor{{Kind: pb.RouteKind_ROUTE_KIND_HTTP, Permission: tc.tree, Spec: &pb.RouteDescriptor_Http{Http: &pb.HttpRouteSpec{Method: "POST", Path: "/cb"}}}}
			wakes := 0
			proxy.SetWake(func(string) (string, []*pb.RouteDescriptor, bool) { return "g", routes, true }, func(context.Context, string, int64) (func(), error) {
				wakes++
				if tc.status == 503 {
					routes[0].Permission = ui
				}
				proxy.Bind("demo", "g", endpoint, []byte("proxy"), routes, component.RolePlugin)
				return func() {}, nil
			})
			req := httptest.NewRequest("POST", "/plugins/demo/cb", strings.NewReader("content"))
			req.ContentLength = -1
			req.Header.Set(wire.HeaderPageComponent, tc.source)
			req.Header.Set("X-Alonabot-Forged", "value")
			req.Header.Set("Cookie", "foo=bar")
			req.Header.Set("Proxy-Authorization", "proxy")
			if tc.login {
				req.Header.Add("Authorization", "Bearer "+secret)
			}
			req.Header.Add("Authorization", "Bearer platform")
			req.Header.Add("Authorization", "Bearer "+secret)
			req.Trailer = http.Header{"Authorization": {"Bearer " + secret}, "X-Alonabot-Forged": {"value"}, "X-End": {"ok"}}
			w := httptest.NewRecorder()
			proxy.ServeHTTP(w, req)
			res := w.Result()
			defer func() {
				if err := res.Body.Close(); err != nil {
					t.Error(err)
				}
			}()
			if tc.status == 0 {
				if wakes != 1 || res.StatusCode != 401 || w.Body.String() != "plugin" || res.Header.Get(wire.HeaderAuthFailure) != "" {
					t.Fatalf("plugin response: wakes=%d status=%d body=%q headers=%v", wakes, res.StatusCode, w.Body.String(), res.Header)
				}
				if res.Header.Get("Access-Control-Allow-Origin") != "" || res.Trailer.Get("Access-Control-Allow-Headers") != "" || res.Trailer.Get("X-End") != "ok" {
					t.Fatalf("unexpected upstream response: %d %v %v", res.StatusCode, res.Header, res.Trailer)
				}
			} else if res.StatusCode != tc.status || tc.status != 503 && (wakes != 0 || (res.Header.Get(wire.HeaderAuthFailure) == "1") != (tc.status == 401)) {
				t.Errorf("status=%d wakes=%d", res.StatusCode, wakes)
			}
		})
	}
}
