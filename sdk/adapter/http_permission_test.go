package adapter

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"github.com/AlonaBot/AlonaBot/sdk/internal/expr"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/AlonaBot/AlonaBot/sdk/permission/request"
)

// TestHTTPPermission checks the standalone listener and the grant exposed after SDK checks.
func TestHTTPPermission(t *testing.T) {
	checks := 0
	check := request.Check(func(_ context.Context, h request.Head) (request.Decision, error) {
		checks++
		if h.Path != "/cb" || h.Method != "POST" || h.RawQuery != "ok" || h.RemoteAddr == "" || !slices.Equal(h.Header.Values("Authorization"), []string{"Bearer platform"}) || len(h.Header) != 1 {
			t.Error("incorrect check input")
		}
		return request.Decision{Allowed: true}, nil
	})
	deny := request.Check(func(context.Context, request.Head) (request.Decision, error) {
		return request.Decision{Status: 401}, nil
	})
	for _, tc := range []struct {
		condition     request.Condition
		status, calls int
	}{
		{request.OwnPage, 403, 0},
		{request.WebUI, 403, 0},
		{request.Anyone, 204, 0},
		{check.Or(request.Anyone), 204, 0},
		{check.And(request.WebUI), 403, 0},
		{request.OwnPage.Or(check), 204, 1},
		{deny, 401, 0},
	} {
		checks = 0
		route := registry.HTTPRoute{Method: "POST", Path: "/cb", Permission: expr.RequestTree(tc.condition), Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !expr.RequestTree(tc.condition).HasChecks() && r.Header.Get("Authorization") != "" {
				t.Error("public handler received platform credentials")
			}
			if r.Header.Get(wire.HeaderAdminGrant) != "" || r.Trailer.Get("Authorization") != "" {
				t.Error("standalone identity leaked")
			}
			w.WriteHeader(204)
		})}
		bot := Bot{lifetime: t.Context(), routes: []registry.HTTPRoute{route}}
		r := httptest.NewRequest("POST", "/cb?ok", nil)
		r.Header.Set(wire.HeaderAdminGrant, "forged")
		r.Header.Set("Cookie", "private")
		r.Header.Set("Proxy-Authorization", "private")
		r.Header.Add("Authorization", "Bearer platform")
		r.Header.Add("Authorization", "Bearer bot")
		r.Trailer = http.Header{"Authorization": {"Bearer bot"}}
		w := httptest.NewRecorder()
		bot.Handler("bot").ServeHTTP(w, r)
		if w.Code != tc.status || checks != tc.calls {
			t.Errorf("status=%d checks=%d, want %d and %d", w.Code, checks, tc.status, tc.calls)
		}
	}
	for _, tc := range []struct {
		condition  request.Condition
		own, grant bool
	}{
		{request.WebUI.And(check), false, true},
		{request.OwnPage.Or(check), true, true},
		{request.OwnPage.Or(check), false, false},
		{request.WebUI.And(deny).Or(check), false, false},
	} {
		r := httptest.NewRequest("POST", "/cb?ok", nil)
		r.Header.Set(wire.HeaderAdminGrant, "grant")
		r.Header.Set("Authorization", "Bearer platform")
		route := registry.HTTPRoute{Permission: expr.RequestTree(tc.condition)}
		if !route.Admit(httptest.NewRecorder(), r, true, tc.own) || (r.Header.Get(wire.HeaderAdminGrant) != "") != tc.grant {
			t.Error("wrong grant for successful branch")
		}
	}
}
