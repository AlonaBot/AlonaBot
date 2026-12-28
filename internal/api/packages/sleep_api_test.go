package packages_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	packageapi "github.com/AlonaBot/AlonaBot/internal/api/packages"
	"github.com/AlonaBot/AlonaBot/internal/core/auth"
	components "github.com/AlonaBot/AlonaBot/internal/core/component"
	"github.com/AlonaBot/AlonaBot/internal/core/lifecycle"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/shared/concurrent"
)

type wakeComponents struct {
	wakes map[string]int
}

func (c *wakeComponents) EnsureActive(_ context.Context, id string, _ int64) (func(), error) {
	if c.wakes == nil {
		c.wakes = make(map[string]int)
	}
	c.wakes[id]++
	return func() {}, nil
}

// TestWakeEndpoint 验证休眠组件手动唤醒接口对休眠态、活跃态、停用态与不存在组件的处理。
func TestWakeEndpoint(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	store, err := state.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := store.Component.AddInstall(ctx, component.Install{PluginID: "sleeper", Role: component.RolePlugin, BuildDigest: []byte{}}); err != nil {
		t.Fatal(err)
	}
	if err := store.Component.SetEnabled(ctx, "sleeper", true); err != nil {
		t.Fatal(err)
	}
	if err := store.Component.SetRuntimeStatus(ctx, "sleeper", component.RuntimeStatus{State: component.RuntimeSuspended}); err != nil {
		t.Fatal(err)
	}

	token, err := auth.InitToken(ctx, store.Admin, dir)
	if err != nil {
		t.Fatal(err)
	}
	waker := &wakeComponents{}
	authentication := auth.New(store.Admin, time.Now, &url.URL{Scheme: "http", Host: "localhost"}, dir)
	routes := http.NewServeMux()
	(&packageapi.HTTPHandler{Store: store, Sleep: &components.Sleep{Store: store.Component, EnsureActive: waker.EnsureActive, Gate: &lifecycle.Gate{}, Locks: &concurrent.KeyedLock[string]{}}}).SleepRoutes(routes)
	handler := authentication.Require(routes)
	post := func(path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, path, nil)
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}

	// 1. 休眠态组件经 EnsureActive 唤醒。
	if w := post("/api/v1/plugins/sleeper/wake"); w.Code != http.StatusOK {
		t.Fatalf("wake suspended: got %d body=%s", w.Code, w.Body.String())
	}
	if waker.wakes["sleeper"] != 1 {
		t.Fatalf("expected 1 EnsureActive call, got %d", waker.wakes["sleeper"])
	}

	// 2. 已激活组件幂等返回 200，不重复触发唤醒。
	if err := store.Component.SetRuntimeStatus(ctx, "sleeper", component.RuntimeStatus{State: component.RuntimeActive}); err != nil {
		t.Fatal(err)
	}
	if w := post("/api/v1/plugins/sleeper/wake"); w.Code != http.StatusOK {
		t.Fatalf("wake active: got %d body=%s", w.Code, w.Body.String())
	}
	if waker.wakes["sleeper"] != 1 {
		t.Fatalf("active component should not re-wake, got %d", waker.wakes["sleeper"])
	}

	// 3. 已停用组件拒绝唤醒。
	if err := store.Component.SetEnabled(ctx, "sleeper", false); err != nil {
		t.Fatal(err)
	}
	if w := post("/api/v1/plugins/sleeper/wake"); w.Code != http.StatusPreconditionFailed {
		t.Fatalf("wake disabled: got %d want %d body=%s", w.Code, http.StatusPreconditionFailed, w.Body.String())
	}

	// 4. 不存在的组件返回 404。
	if w := post("/api/v1/plugins/missing/wake"); w.Code != http.StatusNotFound {
		t.Fatalf("wake missing: got %d want %d body=%s", w.Code, http.StatusNotFound, w.Body.String())
	}
}
