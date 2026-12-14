package sdk

import (
	"github.com/AlonaBot/AlonaBot/sdk/agent/hook"
	"github.com/AlonaBot/AlonaBot/sdk/rpc"
)

// AgentHook starts registering a modifying Agent hook or goal checker with a stable ID.
//
// Run your initializer before other hooks in the same phase with the default priority.
//
//	p.AgentHook(hook.BeforeRun, "initialize").Priority(-1).Handle(func(c *sdk.AgentHookContext, in hook.RunInput) (hook.RunPatch, error) {
//		return hook.RunPatch{}, nil
//	})
//
// Register your checker to evaluate saved runs against a goal's condition.
//
//	p.AgentHook(goal.Checker, "invoice_total").Handle(func(c *sdk.AgentHookContext, in goal.CheckerInput) (goal.Evaluation, error) {
//		if len(in.Runs) == 0 || in.Runs[len(in.Runs)-1].Text != "$42.00" {
//			return goal.Evaluation{Verdict: goal.NotMet, Reason: "The total is not $42.00 yet."}, nil
//		}
//		return goal.Evaluation{Verdict: goal.Met}, nil
//	})
//
// The service permits calls from the Agent and supports controlled reentry.
// Use RPC with the checker declaration if you need to configure its access or reentry.
//
// See [AI Hook].
//
// [AI Hook]: https://alonabot.github.io/en/docs/advanced/hooks#ai-hook
func (p *Plugin) AgentHook[In, Out any](phase func(string) rpc.Method[In, Out], id string) *agentHookBuilder[In, Out] {
	return registerAgentHook(&p.scope, phase, id)
}

// AgentHook starts registering a modifying Agent hook or goal checker with a stable ID.
//
//	sub.AgentHook(hook.BeforeRun, "initialize").Handle(func(c *sdk.AgentHookContext, in hook.RunInput) (hook.RunPatch, error) {
//		return hook.RunPatch{}, nil
//	})
//
// The service permits calls from the Agent and supports controlled reentry.
// Use RPC with the checker declaration if you need to configure its access or reentry.
//
// See [Plugin.AgentHook] for more examples.
func (s *SubPlugin) AgentHook[In, Out any](phase func(string) rpc.Method[In, Out], id string) *agentHookBuilder[In, Out] {
	return registerAgentHook(&s.scope, phase, id)
}

// AgentObserver starts registering a read-only Agent observer with a stable ID.
//
//	p.AgentObserver(hook.AfterRun, "audit").Handle(func(c *sdk.AgentHookContext, out hook.RunOutcome) error {
//		c.Logger().Info("The Agent run ended.", "run_id", out.Meta.RunID)
//		return nil
//	})
//
// See [AI Hook].
//
// [AI Hook]: https://alonabot.github.io/en/docs/advanced/hooks#ai-hook
func (p *Plugin) AgentObserver[In any](phase func(string) rpc.Method[In, hook.Observed], id string) *agentObserverBuilder[In] {
	return registerAgentObserver[In](&p.scope, phase, id)
}

// AgentObserver starts registering a read-only Agent observer with a stable ID.
//
//	sub.AgentObserver(hook.AfterRun, "audit").Handle(func(c *sdk.AgentHookContext, out hook.RunOutcome) error {
//		c.Logger().Info("The Agent run ended.", "run_id", out.Meta.RunID)
//		return nil
//	})
//
// See [Plugin.AgentObserver] for more examples.
func (s *SubPlugin) AgentObserver[In any](phase func(string) rpc.Method[In, hook.Observed], id string) *agentObserverBuilder[In] {
	return registerAgentObserver[In](&s.scope, phase, id)
}

// registerAgentHook binds a modifying hook or checker with fixed service access.
func registerAgentHook[In, Out any](scope *pluginScope, phase func(string) rpc.Method[In, Out], id string) *agentHookBuilder[In, Out] {
	return &agentHookBuilder[In, Out]{service: registerAgentService(scope, phase(id))}
}

// registerAgentService grants the Agent access and permits controlled reentry by default.
func registerAgentService[In, Out any](scope *pluginScope, method rpc.Method[In, Out]) *rpcBuilder[In, Out] {
	return registerRPC(scope, method).Access(rpc.AccessAllowlist, "@agent").Reentrant()
}

// registerAgentObserver binds the observer to its typed RPC descriptor.
func registerAgentObserver[In any](scope *pluginScope, phase func(string) rpc.Method[In, hook.Observed], id string) *agentObserverBuilder[In] {
	return &agentObserverBuilder[In]{service: registerAgentService(scope, phase(id))}
}

// agentHookBuilder configures a modifying hook or checker with fixed service access.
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

// Handle binds the typed callback for this hook or checker.
//
//	p.AgentHook(hook.BeforeRun, "initialize").Handle(func(c *sdk.AgentHookContext, in hook.RunInput) (hook.RunPatch, error) {
//		c.Logger().Info("Agent run is starting", "run_id", in.Meta.RunID, "caller", c.Caller())
//		return hook.RunPatch{}, nil
//	})
//
// Run rejects missing, duplicate or nil callbacks.
func (b *agentHookBuilder[In, Out]) Handle(fn func(*AgentHookContext, In) (Out, error)) {
	if fn == nil {
		b.service.bind(nil)
		return
	}
	b.service.bind(func(c serviceView, in In) (Out, error) { return fn(&AgentHookContext{c}, in) })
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
//		c.Logger().Info("Agent run finished", "run_id", out.Meta.RunID, "history_written", out.HistoryWritten)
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

var (
	_ Builder[func(*AgentHookContext, hook.RunInput) (hook.RunPatch, error)] = (*agentHookBuilder[hook.RunInput, hook.RunPatch])(nil)
	_ Builder[func(*AgentHookContext, hook.RunOutcome) error]                = (*agentObserverBuilder[hook.RunOutcome])(nil)
)
