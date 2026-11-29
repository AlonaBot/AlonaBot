//go:build unix

package app

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/core/manage"
)

// TestCoreLifecycleEndpoints 经真实 Core 与管理认证验证生命周期能力查询、并发 409 互斥、重启与停机闭环。
func TestCoreLifecycleEndpoints(t *testing.T) {
	// 1. 验证重启请求：认证拦截、参数校验、202 接受、并发 409 不带 affected，以及释放锁后的 RestartSpec。
	h := newWebUIHarness(t)
	h.start(nil)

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

	// 立即发起并发停机应触发 409 Conflict，且响应严格不包含 affected 数组。
	_, conflictBody := h.expect("POST", "/api/v1/core/lifecycle/shutdown", map[string]any{"confirm": true}, true, http.StatusConflict, "already in progress")
	if strings.Contains(string(conflictBody), `"affected"`) {
		t.Fatalf("lifecycle conflict must not contain affected array: %s", conflictBody)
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

	// 2. 验证带 confirm: true 的停机闭环：返回 202 并优雅退出且不请求重启。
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
