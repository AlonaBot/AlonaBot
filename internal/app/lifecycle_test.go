//go:build unix

package app

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/core/adminauth"
	"github.com/AlonaBot/AlonaBot/internal/core/manage"
)

// startRestartableHarness 启动支持重启交接的测试 Core，并登记停止清理。
func startRestartableHarness(h *webUIHarness) {
	h.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	core, err := Start(ctx, Options{DataDir: h.dir, RestartSupported: true})
	if err != nil {
		cancel()
		h.t.Fatal(err)
	}
	h.core, h.cancel = core, cancel
	if h.token == "" {
		raw, err := os.ReadFile(filepath.Join(h.dir, adminauth.FirstTokenFile))
		if err != nil {
			h.t.Fatal(err)
		}
		h.token = strings.TrimSpace(string(raw))
	}
}

// TestCoreLifecycleEndpoints 经真实 Core 与管理认证验证库模式能力收敛、CLI 重启闭环、双向 409 互斥与停机闭环。
func TestCoreLifecycleEndpoints(t *testing.T) {
	// 1. 验证库模式默认不具备重启接管闭环：can_restart/can_self_update 为 false，重启返回 412，停机仍可用。
	libHarness := newWebUIHarness(t)
	libHarness.start(nil)
	_, libBody := libHarness.expect("GET", "/api/v1/core/lifecycle", nil, true, http.StatusOK, `"environment"`)
	var libCaps manage.CoreLifecycleCapabilities
	if err := json.Unmarshal(libBody, &libCaps); err != nil {
		t.Fatalf("unmarshal library capabilities: %v\nbody=%s", err, libBody)
	}
	if libCaps.CanRestart || libCaps.CanSelfUpdate || !libCaps.CanShutdown {
		t.Fatalf("library mode capabilities = %+v, want can_restart=false can_self_update=false can_shutdown=true", libCaps)
	}
	libHarness.expect("POST", "/api/v1/core/lifecycle/restart", map[string]any{}, true, http.StatusPreconditionFailed, "unavailable")
	libHarness.stop()

	// 2. 验证接入重启接管的入口：认证拦截、参数校验、202 接受、并发停机与组件操作 409 不带 affected，以及释放锁后的 RestartSpec。
	h := newWebUIHarness(t)
	startRestartableHarness(h)

	h.expect("GET", "/api/v1/core/lifecycle", nil, false, http.StatusUnauthorized, "unauthorized")
	h.expect("GET", "/api/v1/core/update/status", nil, false, http.StatusUnauthorized, "unauthorized")

	_, body := h.expect("GET", "/api/v1/core/lifecycle", nil, true, http.StatusOK, `"environment"`)
	var capabilities manage.CoreLifecycleCapabilities
	if err := json.Unmarshal(body, &capabilities); err != nil {
		t.Fatalf("unmarshal lifecycle capabilities: %v\nbody=%s", err, body)
	}
	if !capabilities.CanRestart || !capabilities.CanShutdown || capabilities.ExecutablePath == "" {
		t.Fatalf("unexpected capabilities: %+v", capabilities)
	}

	_, statusBody := h.expect("GET", "/api/v1/core/update/status", nil, true, http.StatusOK, `"idle"`)
	var status manage.CoreUpdateStatus
	if err := json.Unmarshal(statusBody, &status); err != nil {
		t.Fatalf("unmarshal update status: %v\nbody=%s", err, statusBody)
	}
	if status.State != manage.CoreUpdateIdle {
		t.Fatalf("got state=%q, want idle", status.State)
	}

	h.expect("POST", "/api/v1/core/lifecycle/shutdown", map[string]any{"confirm": false}, true, http.StatusBadRequest, "confirm")
	h.expect("POST", "/api/v1/core/lifecycle/restart", map[string]any{"unknown_field": true}, true, http.StatusBadRequest, "invalid request JSON")

	_, restartBody := h.expect("POST", "/api/v1/core/lifecycle/restart", map[string]any{}, true, http.StatusAccepted, `"restarting"`)
	var restartReply struct {
		Status            string `json:"status"`
		PreviousStartedAt string `json:"previous_started_at"`
	}
	if err := json.Unmarshal(restartBody, &restartReply); err != nil {
		t.Fatalf("unmarshal restart reply: %v\nbody=%s", err, restartBody)
	}
	if _, err := time.Parse(time.RFC3339, restartReply.PreviousStartedAt); err != nil {
		t.Fatalf("invalid previous_started_at=%q: %v", restartReply.PreviousStartedAt, err)
	}

	// 立即发起并发停机及并发组件构建任务均应触发 409 Conflict，且响应严格不包含 affected 数组。
	_, conflictBody := h.expect("POST", "/api/v1/core/lifecycle/shutdown", map[string]any{"confirm": true}, true, http.StatusConflict, "already in progress")
	if strings.Contains(string(conflictBody), `"affected"`) {
		t.Fatalf("lifecycle conflict must not contain affected array: %s", conflictBody)
	}
	_, taskConflictBody := h.expect("POST", "/api/v1/packages/install", map[string]any{"Source": "AlonaBot/demo", "Build": true}, true, http.StatusConflict, "already in progress")
	if strings.Contains(string(taskConflictBody), `"affected"`) {
		t.Fatalf("package task conflict must not contain affected array: %s", taskConflictBody)
	}

	waitDone := make(chan error, 1)
	go func() { waitDone <- h.core.Wait() }()
	select {
	case err := <-waitDone:
		if err != nil {
			t.Fatalf("core.Wait after restart: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for Core to stop after restart request")
	}

	spec, shouldRestart, err := h.core.RestartSpec()
	if err != nil || !shouldRestart || spec.Executable == "" || spec.DataDir != h.dir {
		t.Fatalf("RestartSpec()=(%+v, %v, %v), want restart ready", spec, shouldRestart, err)
	}

	// 3. 验证带 confirm: true 的停机闭环：返回 202 并优雅退出且不请求重启。
	shutdownHarness := newWebUIHarness(t)
	shutdownHarness.start(nil)
	shutdownHarness.expect("POST", "/api/v1/core/lifecycle/shutdown", map[string]any{"confirm": true}, true, http.StatusAccepted, `"shutting_down"`)

	shutdownDone := make(chan error, 1)
	go func() { shutdownDone <- shutdownHarness.core.Wait() }()
	select {
	case err := <-shutdownDone:
		if err != nil {
			t.Fatalf("core.Wait after shutdown: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for Core to stop after shutdown request")
	}

	_, shouldRestart, err = shutdownHarness.core.RestartSpec()
	if err != nil || shouldRestart {
		t.Fatalf("RestartSpec after shutdown = (%v, %v), want (false, nil)", shouldRestart, err)
	}
}
