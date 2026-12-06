//go:build unix

package runtime

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/core/host"
	"github.com/AlonaBot/AlonaBot/internal/core/logging"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/core/supervisor"
	"github.com/AlonaBot/AlonaBot/internal/tune"
)

// TestStopAllWhileObservingExit 验证残留进程树只占用本槽预算，健康组件仍能完成 OnStop。
func TestStopAllWhileObservingExit(t *testing.T) {
	const (
		orphanID = "orphan_tree"
		goodID   = "healthy_stop"
		phase    = time.Second
	)
	ctx := t.Context()
	dir := t.TempDir()
	fixture := filepath.Join(dir, "stopplugin")
	if output, err := exec.CommandContext(ctx, "go", "build", "-o", fixture, "./testdata/stopplugin").CombinedOutput(); err != nil {
		t.Fatalf("build shutdown fixture: %v\n%s", err, output)
	}
	store, err := state.Open(ctx, filepath.Join(dir, "data"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	values := tune.Defaults()
	values.StopTotal, values.StopDrain, values.StopOnStop = phase, phase/4, phase/2
	timing := host.NewStopTiming(values)
	stopping := make(chan struct{})
	c := New(Options{Store: store, Values: values, Stopping: stopping, Lifetime: ctx})
	logs, err := logging.Open(logging.Options{Format: logging.FormatText, Stderr: os.Stderr, BufferRecords: values.LogBufferRecords})
	if err != nil {
		t.Fatal(err)
	}

	// 1. 通过 Supervisor 启动两个独立 SDK 进程，分别占用自己的运行槽。
	start := func(id string, args ...string) *runningComponent {
		generation := state.DevelopmentGenerationPrefix + id
		digest := make([]byte, launchRandomBytes)
		pluginDir := filepath.Join(dir, id)
		if err := os.Mkdir(pluginDir, 0o700); err != nil {
			t.Fatal(err)
		}
		install := state.Install{PluginID: id, Role: state.RolePlugin, Source: state.DevelopmentSource, BuildDigest: digest}
		if err := store.AddInstall(ctx, install); err != nil {
			t.Fatal(err)
		}
		if err := store.AddGeneration(ctx, id, generation, emptyConfig); err != nil {
			t.Fatal(err)
		}
		r := &runningComponent{id: id, install: install, caller: router.NewCaller(id, generation)}
		err := c.launch(ctx, r, supervisor.Spec{
			PluginID: id, Role: state.RolePlugin, PluginDir: pluginDir, Executable: fixture, BuildDigest: digest,
			GenerationID: generation, Development: true, NewCandidate: true, Bootstrap: Bootstrap(generation),
			Args: args, Limits: host.NewLimits(values), Stop: timing, Log: logs.Plugin(id, generation),
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if c.current(id) != nil {
				if err := r.process.Process.KillTree(); err != nil {
					t.Error(err)
				}
			}
		})
		return r
	}
	orphan := start(orphanID)
	onStop := filepath.Join(dir, "on-stop")
	healthy := start(goodID, onStop)

	// 2. 只终止领头进程，持有逐插件锁使观察者到共同截止时仍在清理。
	unlock := sync.OnceFunc(store.LockPlugin(orphanID))
	defer unlock()
	leader, err := os.FindProcess(orphan.process.Process.Pid())
	if err != nil {
		t.Fatal(err)
	}
	if err := leader.Kill(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-orphan.process.Process.Exited():
	case <-time.After(phase):
		t.Fatal("orphan leader was not reaped")
	}
	if empty, err := orphan.process.Process.WaitTree(time.Now()); err != nil || empty {
		t.Fatalf("want a residual process tree, got empty=%v, err=%v", empty, err)
	}
	if err := c.handleExit(ctx, componentExit{running: orphan, sessionKey: orphan.caller.SessionKey}); err != nil {
		t.Fatal(err)
	}
	close(stopping)

	// 3. 共同截止约束残留槽，健康进程仍按 STOPPING 给出的期限完成回调。
	t0 := time.Now()
	stopped := make(chan struct{})
	var pending bool
	var stopErr error
	go func() {
		pending, stopErr = c.StopAll(t0, timing)
		close(stopped)
	}()
	defer func() {
		unlock()
		<-stopped
		if released, err := c.FinishShutdown(); err != nil || !released {
			t.Errorf("finish shutdown after releasing observer: released=%v, err=%v", released, err)
		}
	}()
	select {
	case <-stopped:
	case <-time.After(2 * phase):
		t.Fatal("shutdown waited past the common deadline for the residual tree")
	}
	if !pending || !errors.Is(stopErr, context.DeadlineExceeded) || !strings.Contains(stopErr.Error(), orphanID) || c.current(orphanID) != orphan || c.startGate(orphanID) == nil {
		t.Fatalf("residual slot or deadline error lost: pending=%v, err=%v", pending, stopErr)
	}
	if exited := healthy.process.Process.ExitState(); c.current(goodID) != nil || exited == nil || !exited.Success() {
		t.Fatalf("healthy component did not stop normally: %v, stop error: %v", exited, stopErr)
	}
	observation, err := os.ReadFile(onStop)
	if err != nil {
		t.Fatal(err)
	}
	var started, finished, deadline int64
	if _, err := fmt.Sscan(string(observation), &started, &finished, &deadline); err != nil {
		t.Fatal(err)
	}
	if started < t0.UnixNano() || finished < started || finished >= deadline || deadline > t0.Add(timing.Total).UnixNano() {
		t.Fatalf("OnStop did not complete within its STOPPING deadline: start=%d finish=%d deadline=%d", started, finished, deadline)
	}
}
