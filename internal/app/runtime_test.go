package app

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/componentresources"
	"github.com/AlonaBot/AlonaBot/internal/core/host"
	"github.com/AlonaBot/AlonaBot/internal/core/process"
	"github.com/AlonaBot/AlonaBot/internal/core/runtime"
	"github.com/AlonaBot/AlonaBot/internal/development"
	"github.com/AlonaBot/AlonaBot/internal/oslock"
	"github.com/AlonaBot/AlonaBot/sdk"
)

// TestDisconnectedComponentKeepsLocks 验证同进程断链后的待回调实例继续占有运行槽与系统锁。
func TestDisconnectedComponentKeepsLocks(t *testing.T) {
	const id = "held_callback"
	entered, gate := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })
	defer release()
	plugin := sdk.NewPlugin()
	plugin.OnStop(func(context.Context) error {
		close(entered)
		<-gate
		return nil
	})
	dir, listen := t.TempDir(), "127.0.0.1:0"
	resources := componentresources.Resources{Manifest: []byte("id: held_callback\nname: Held Callback\nversion: 1.0.0\nsource: github.com/example/held_callback\n")}
	core, err := Start(t.Context(), Options{DataDir: dir, Listen: &listen, RestartSupported: true,
		Args:       []string{"STOP_TOTAL=200ms", "STOP_DRAIN=50ms", "STOP_ONSTOP=50ms"},
		Components: []runtime.DevelopmentSource{development.PluginComponent(plugin).WithResources(componentresources.Binding{Resources: resources}).Resolve}})
	if err != nil {
		t.Fatal(err)
	}

	// 1. 关闭真实传输，让 SDK 进入仍持有资源的退出回调。
	if err := core.assembly.runtime.Instance(id).Session.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("SDK did not enter OnStop after disconnect")
	}
	if err := core.Wait(); err == nil || !strings.Contains(err.Error(), id) || !strings.Contains(err.Error(), "STOP_TOTAL") {
		t.Fatalf("wait error = %v", err)
	}
	if current := core.assembly.runtime.State(id); current != host.StateStopping.String() {
		t.Fatalf("runtime state = %q, want Stopping", current)
	}
	if lock, err := process.LockRuntime(filepath.Join(dir, "plugins", id)); !errors.Is(err, oslock.ErrLocked) {
		if lock != nil {
			_ = lock.Unlock()
		}
		t.Fatalf("runtime lock during callback: %v", err)
	}

	// 2. 实际返回后，延迟清理归还组件槽和 Core 实例锁。
	release()
	waitTaskState(t, func() bool {
		lock, err := oslock.TryLock(filepath.Join(dir, "core.lock"))
		if errors.Is(err, oslock.ErrLocked) {
			return false
		}
		if err != nil {
			t.Fatal(err)
		}
		if err := lock.Unlock(); err != nil {
			t.Fatal(err)
		}
		return true
	})
	if current := core.assembly.runtime.State(id); current != "" {
		t.Fatalf("runtime state after callback = %q", current)
	}
}
