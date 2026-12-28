package sdk

import (
	"github.com/AlonaBot/AlonaBot/sdk/agent/hook"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/permission/caller"
	"github.com/AlonaBot/AlonaBot/sdk/rpc"
)

// AgentHook starts registering a modifying Agent hook with a stable ID.
//
// Run your initializer before other hooks in the same phase with the default priority.
//
//	p.AgentHook(hook.BeforeRun, "initialize").Priority(-1).Handle(func(c *sdk.AgentHookContext, in hook.RunInput) (hook.RunPatch, error) {
//		return hook.RunPatch{}, nil
//	})
//
// The service permits calls from the Agent and supports controlled reentry.
// Use RPC with the hook declaration if you need to configure its access or reentry.
//
// See [AI Hook].
//
// [AI Hook]: https://alonabot.github.io/en/docs/advanced/agent-hooks
func (p *Plugin) AgentHook[In, Out any](phase func(string) rpc.Method[In, Out], id string) *agentHookBuilder[In, Out] {
	return registerAgentHook(&p.scope, phase, id)
}

// AgentHook starts registering a modifying Agent hook with a stable ID.
//
//	sub.AgentHook(hook.BeforeRun, "initialize").Handle(func(c *sdk.AgentHookContext, in hook.RunInput) (hook.RunPatch, error) {
//		return hook.RunPatch{}, nil
//	})
//
// The service permits calls from the Agent and supports controlled reentry.
// Use RPC with the hook declaration if you need to configure its access or reentry.
//
// See [Plugin.AgentHook] for more examples.
func (s *SubPlugin) AgentHook[In, Out any](phase func(string) rpc.Method[In, Out], id string) *agentHookBuilder[In, Out] {
	return registerAgentHook(&s.scope, phase, id)
}

// AgentObserver starts registering a read-only Agent observer with a stable ID.
//
//	p.AgentObserver(hook.AfterRun, "audit").Handle(func(c *sdk.AgentHookContext, out hook.RunOutcome) error {
//		slog.Info("The Agent run ended.", "run_id", out.Meta.RunID)
//		return nil
//	})
//
// See [AI Hook].
//
// [AI Hook]: https://alonabot.github.io/en/docs/advanced/agent-hooks
func (p *Plugin) AgentObserver[In any](phase func(string) rpc.Method[In, hook.Observed], id string) *agentObserverBuilder[In] {
	return registerAgentObserver[In](&p.scope, phase, id)
}

// AgentObserver starts registering a read-only Agent observer with a stable ID.
//
//	sub.AgentObserver(hook.AfterRun, "audit").Handle(func(c *sdk.AgentHookContext, out hook.RunOutcome) error {
//		slog.Info("The Agent run ended.", "run_id", out.Meta.RunID)
//		return nil
//	})
//
// See [Plugin.AgentObserver] for more examples.
func (s *SubPlugin) AgentObserver[In any](phase func(string) rpc.Method[In, hook.Observed], id string) *agentObserverBuilder[In] {
	return registerAgentObserver[In](&s.scope, phase, id)
}

// registerAgentHook binds a modifying hook with fixed service access.
func registerAgentHook[In, Out any](scope *pluginScope, phase func(string) rpc.Method[In, Out], id string) *agentHookBuilder[In, Out] {
	return &agentHookBuilder[In, Out]{service: registerAgentService(scope, phase(id))}
}

// registerAgentService grants the Agent access and permits controlled reentry by default.
func registerAgentService[In, Out any](scope *pluginScope, method rpc.Method[In, Out]) *rpcBuilder[In, Out] {
	return registerRPC(scope, method).Permission(caller.ID("@agent")).Reentrant()
}

// registerAgentObserver binds the observer to its typed RPC descriptor.
func registerAgentObserver[In any](scope *pluginScope, phase func(string) rpc.Method[In, hook.Observed], id string) *agentObserverBuilder[In] {
	return &agentObserverBuilder[In]{service: registerAgentService(scope, phase(id))}
}

// agentHookBuilder configures a modifying hook with fixed service access.
type agentHookBuilder[In, Out any] struct {
	service *rpcBuilder[In, Out]
}

// Priority sets the hook order, with lower values first.
//
//	p.AgentHook(hook.BeforeRun, "initialize").Priority(10).Handle(func(c *sdk.AgentHookContext, in hook.RunInput) (hook.RunPatch, error) {
//		return hook.RunPatch{}, nil
//	})
func (b *agentHookBuilder[In, Out]) Priority(priority int32) *agentHookBuilder[In, Out] {
	b.service.Priority(priority)
	return b
}

// Optional lets the Agent skip the hook on a call-level error.
//
//	p.AgentHook(hook.BeforeRun, "initialize").Optional().Handle(func(c *sdk.AgentHookContext, in hook.RunInput) (hook.RunPatch, error) {
//		return hook.RunPatch{}, nil
//	})
func (b *agentHookBuilder[In, Out]) Optional() *agentHookBuilder[In, Out] {
	b.service.Optional()
	return b
}

// Handle binds the typed callback for this hook.
//
//	p.AgentHook(hook.BeforeRun, "initialize").Handle(func(c *sdk.AgentHookContext, in hook.RunInput) (hook.RunPatch, error) {
//		slog.Info("Agent run is starting", "run_id", in.Meta.RunID, "caller", c.Caller())
//		return hook.RunPatch{}, nil
//	})
//
// Run rejects missing, duplicate or nil callbacks.
func (b *agentHookBuilder[In, Out]) Handle(fn func(*AgentHookContext, In) (Out, error)) {
	if fn == nil {
		b.service.bind(nil)
		return
	}
	b.service.bind(func(c serviceView, in In) (Out, error) {
		out, err := fn(&AgentHookContext{c}, in)
		if err != nil {
			return out, err
		}
		// Older Agents ignore unknown JSON fields and would promote reference material to system instructions.
		switch patch := any(out).(type) {
		case hook.RunPatch:
			if input, ok := any(in).(hook.RunInput); ok {
				err = checkInjectionPositions(input.Meta, patch.Injections)
			}
		case hook.RequestPatch:
			if input, ok := any(in).(hook.RequestInput); ok {
				err = checkInjectionPositions(input.Meta, patch.Injections)
			}
		}
		return out, err
	})
}

// checkInjectionPositions prevents a positional upsert from losing its role on an older Agent.
func checkInjectionPositions(meta hook.Meta, changes []hook.InjectionChange) error {
	if !meta.InjectionPositions {
		for _, c := range changes {
			if c.Op == hook.Upsert && c.Position != "" && c.Position != hook.System {
				return errcode.FailedPrecondition.New("agent does not support injection positions")
			}
		}
	}
	return nil
}

// agentObserverBuilder collects an Agent observation callback and its order.
type agentObserverBuilder[In any] struct {
	service *rpcBuilder[In, hook.Observed]
}

// Priority sets observer order, with lower values first.
//
//	p.AgentObserver(hook.AfterRun, "audit").Priority(10).Handle(func(c *sdk.AgentHookContext, out hook.RunOutcome) error {
//		return nil
//	})
func (b *agentObserverBuilder[In]) Priority(priority int32) *agentObserverBuilder[In] {
	b.service.Priority(priority)
	return b
}

// Optional marks the service optional for discovery.
//
//	p.AgentObserver(hook.AfterRun, "audit").Optional().Handle(func(c *sdk.AgentHookContext, out hook.RunOutcome) error {
//		return nil
//	})
func (b *agentObserverBuilder[In]) Optional() *agentObserverBuilder[In] {
	b.service.Optional()
	return b
}

// Handle binds the callback. The Agent logs execution errors and continues to the next observer.
//
//	p.AgentObserver(hook.AfterRun, "audit").Handle(func(c *sdk.AgentHookContext, out hook.RunOutcome) error {
//		slog.Info("Agent run finished", "run_id", out.Meta.RunID, "history_written", out.HistoryWritten)
//		return nil
//	})
//
// Run rejects a nil callback.
func (b *agentObserverBuilder[In]) Handle(fn func(*AgentHookContext, In) error) {
	if fn == nil {
		b.service.bind(nil)
		return
	}
	b.service.bind(func(c serviceView, in In) (hook.Observed, error) {
		return hook.Observed{}, fn(&AgentHookContext{c}, in)
	})
}
