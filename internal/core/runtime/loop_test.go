package runtime

import (
	"testing"

	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
)

// TestLateExitKeepsReplacement 验证旧代次相同的退出观察无法撤销新 Session 的运行槽。
func TestLateExitKeepsReplacement(t *testing.T) {
	const id, generation = "component", "dev:component"
	runtime := &Runtime{}
	old := &runningComponent{id: id, install: state.Install{PluginID: id}, caller: router.NewCaller(id, generation)}
	runtime.reserve(old)
	late := componentExit{running: old, sessionKey: old.caller.SessionKey, cleanup: &exitCleanup{}}
	runtime.release(old)
	current := &runningComponent{id: id, install: old.install, caller: router.NewCaller(id, generation), bound: true}
	runtime.reserve(current)

	if err := runtime.handleExit(t.Context(), late); err != nil {
		t.Fatal(err)
	}
	if err := runtime.handleExit(t.Context(), componentExit{running: current, sessionKey: late.sessionKey, cleanup: late.cleanup}); err != nil {
		t.Fatal(err)
	}
	if err := runtime.handleExit(t.Context(), componentExit{running: current, sessionKey: current.caller.SessionKey, cleanup: late.cleanup}); err != nil {
		t.Fatal(err)
	}
	if runtime.current(id) != current || !current.bound {
		t.Fatal("a late exit changed the replacement slot or its binding")
	}
}
