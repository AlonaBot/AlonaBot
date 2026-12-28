package sdk

import (
	"github.com/AlonaBot/AlonaBot/sdk/agent/hook"
	"github.com/AlonaBot/AlonaBot/sdk/agent/hook/compact"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/permission/caller"
	"github.com/AlonaBot/AlonaBot/sdk/rpc"
)

const (
	agentHookBeforeRun       = "agent.hook.beforerun"
	agentHookBeforeRequest   = "agent.hook.beforerequest"
	agentHookRewriteResponse = "agent.hook.rewriteresponse"
	agentHookRewriteStream   = "agent.hook.rewritestream"
	agentHookBeforeToolCall  = "agent.hook.beforetoolcall"
	agentHookAfterToolCall   = "agent.hook.aftertoolcall"
	agentHookBeforeCompact   = "agent.hook.beforecompact"
	agentHookOnResponse      = "agent.hook.onresponse"
	agentHookAfterRun        = "agent.hook.afterrun"
	agentHookAfterCompact    = "agent.hook.aftercompact"
)

// BeforeAgentRun starts registering a hook that can inspect or edit an Agent run before the tool loop starts.
//
// Run your initializer before other hooks in the same phase with the default priority.
//
//	p.BeforeAgentRun().Priority(-1).Handle(func(c *sdk.AgentHookContext, in hook.RunInput) (hook.RunPatch, error) {
//		return hook.RunPatch{}, nil
//	})
//
// See [AI Hook].
//
// [AI Hook]: https://alonabot.github.io/en/docs/advanced/agent-hooks
func (p *Plugin) BeforeAgentRun() *agentHookBuilder[hook.RunInput, hook.RunPatch] {
	return registerAgentHook[hook.RunInput, hook.RunPatch](&p.scope, agentHookBeforeRun)
}

// BeforeAgentRun starts registering a run-start Agent hook in the subplugin's configuration scope.
//
//	sub.BeforeAgentRun().Handle(func(c *sdk.AgentHookContext, in hook.RunInput) (hook.RunPatch, error) {
//		return hook.RunPatch{}, nil
//	})
//
// See [Plugin.BeforeAgentRun] for more examples.
func (s *SubPlugin) BeforeAgentRun() *agentHookBuilder[hook.RunInput, hook.RunPatch] {
	return registerAgentHook[hook.RunInput, hook.RunPatch](&s.scope, agentHookBeforeRun)
}

// BeforeAgentRequest starts registering a hook that can edit a model request or add prompt injections.
//
//	p.BeforeAgentRequest().Handle(func(c *sdk.AgentHookContext, in hook.RequestInput) (hook.RequestPatch, error) {
//		return hook.RequestPatch{}, nil
//	})
//
// See [AI Hook].
//
// [AI Hook]: https://alonabot.github.io/en/docs/advanced/agent-hooks
func (p *Plugin) BeforeAgentRequest() *agentHookBuilder[hook.RequestInput, hook.RequestPatch] {
	return registerAgentHook[hook.RequestInput, hook.RequestPatch](&p.scope, agentHookBeforeRequest)
}

// BeforeAgentRequest starts registering a model-request Agent hook in the subplugin's configuration scope.
//
//	sub.BeforeAgentRequest().Handle(func(c *sdk.AgentHookContext, in hook.RequestInput) (hook.RequestPatch, error) {
//		return hook.RequestPatch{}, nil
//	})
//
// See [Plugin.BeforeAgentRequest] for more examples.
func (s *SubPlugin) BeforeAgentRequest() *agentHookBuilder[hook.RequestInput, hook.RequestPatch] {
	return registerAgentHook[hook.RequestInput, hook.RequestPatch](&s.scope, agentHookBeforeRequest)
}

// RewriteAgentResponse starts registering a hook that can rewrite a non-streaming model response.
//
//	p.RewriteAgentResponse().Handle(func(c *sdk.AgentHookContext, in hook.ResponseInput) (hook.ResponsePatch, error) {
//		return hook.ResponsePatch{}, nil
//	})
//
// See [AI Hook].
//
// [AI Hook]: https://alonabot.github.io/en/docs/advanced/agent-hooks
func (p *Plugin) RewriteAgentResponse() *agentHookBuilder[hook.ResponseInput, hook.ResponsePatch] {
	return registerAgentHook[hook.ResponseInput, hook.ResponsePatch](&p.scope, agentHookRewriteResponse)
}

// RewriteAgentResponse starts registering a response-rewrite Agent hook in the subplugin's configuration scope.
//
//	sub.RewriteAgentResponse().Handle(func(c *sdk.AgentHookContext, in hook.ResponseInput) (hook.ResponsePatch, error) {
//		return hook.ResponsePatch{}, nil
//	})
//
// See [Plugin.RewriteAgentResponse] for more examples.
func (s *SubPlugin) RewriteAgentResponse() *agentHookBuilder[hook.ResponseInput, hook.ResponsePatch] {
	return registerAgentHook[hook.ResponseInput, hook.ResponsePatch](&s.scope, agentHookRewriteResponse)
}

// RewriteAgentStream starts registering a hook that transforms streaming model text chunks.
//
//	p.RewriteAgentStream().Handle(func(c *sdk.AgentHookContext, in hook.StreamInput) (hook.StreamPatch, error) {
//		return hook.StreamPatch{Texts: []string{in.Text}, State: in.State}, nil
//	})
//
// See [AI Hook].
//
// [AI Hook]: https://alonabot.github.io/en/docs/advanced/agent-hooks
func (p *Plugin) RewriteAgentStream() *agentHookBuilder[hook.StreamInput, hook.StreamPatch] {
	return registerAgentHook[hook.StreamInput, hook.StreamPatch](&p.scope, agentHookRewriteStream)
}

// RewriteAgentStream starts registering a stream-rewrite Agent hook in the subplugin's configuration scope.
//
//	sub.RewriteAgentStream().Handle(func(c *sdk.AgentHookContext, in hook.StreamInput) (hook.StreamPatch, error) {
//		return hook.StreamPatch{Texts: []string{in.Text}, State: in.State}, nil
//	})
//
// See [Plugin.RewriteAgentStream] for more examples.
func (s *SubPlugin) RewriteAgentStream() *agentHookBuilder[hook.StreamInput, hook.StreamPatch] {
	return registerAgentHook[hook.StreamInput, hook.StreamPatch](&s.scope, agentHookRewriteStream)
}

// BeforeAgentToolCall starts registering a hook that can edit arguments or block a tool call.
//
//	p.BeforeAgentToolCall().Handle(func(c *sdk.AgentHookContext, in hook.ToolCallInput) (hook.ToolCallPatch, error) {
//		return hook.ToolCallPatch{}, nil
//	})
//
// See [AI Hook].
//
// [AI Hook]: https://alonabot.github.io/en/docs/advanced/agent-hooks
func (p *Plugin) BeforeAgentToolCall() *agentHookBuilder[hook.ToolCallInput, hook.ToolCallPatch] {
	return registerAgentHook[hook.ToolCallInput, hook.ToolCallPatch](&p.scope, agentHookBeforeToolCall)
}

// BeforeAgentToolCall starts registering a pre-tool-call Agent hook in the subplugin's configuration scope.
//
//	sub.BeforeAgentToolCall().Handle(func(c *sdk.AgentHookContext, in hook.ToolCallInput) (hook.ToolCallPatch, error) {
//		return hook.ToolCallPatch{}, nil
//	})
//
// See [Plugin.BeforeAgentToolCall] for more examples.
func (s *SubPlugin) BeforeAgentToolCall() *agentHookBuilder[hook.ToolCallInput, hook.ToolCallPatch] {
	return registerAgentHook[hook.ToolCallInput, hook.ToolCallPatch](&s.scope, agentHookBeforeToolCall)
}

// AfterAgentToolCall starts registering a hook that can rewrite tool output text shown to the model.
//
//	p.AfterAgentToolCall().Handle(func(c *sdk.AgentHookContext, in hook.ToolResultInput) (hook.ToolResultPatch, error) {
//		return hook.ToolResultPatch{}, nil
//	})
//
// See [AI Hook].
//
// [AI Hook]: https://alonabot.github.io/en/docs/advanced/agent-hooks
func (p *Plugin) AfterAgentToolCall() *agentHookBuilder[hook.ToolResultInput, hook.ToolResultPatch] {
	return registerAgentHook[hook.ToolResultInput, hook.ToolResultPatch](&p.scope, agentHookAfterToolCall)
}

// AfterAgentToolCall starts registering a post-tool-call Agent hook in the subplugin's configuration scope.
//
//	sub.AfterAgentToolCall().Handle(func(c *sdk.AgentHookContext, in hook.ToolResultInput) (hook.ToolResultPatch, error) {
//		return hook.ToolResultPatch{}, nil
//	})
//
// See [Plugin.AfterAgentToolCall] for more examples.
func (s *SubPlugin) AfterAgentToolCall() *agentHookBuilder[hook.ToolResultInput, hook.ToolResultPatch] {
	return registerAgentHook[hook.ToolResultInput, hook.ToolResultPatch](&s.scope, agentHookAfterToolCall)
}

// BeforeAgentCompact starts registering a hook that contributes focus text before conversation compaction.
//
//	p.BeforeAgentCompact().Optional().Handle(func(c *sdk.AgentHookContext, in compact.Input) (compact.Patch, error) {
//		return compact.Patch{AppendFocus: "Keep open questions."}, nil
//	})
//
// See [AI Hook].
//
// [AI Hook]: https://alonabot.github.io/en/docs/advanced/agent-hooks
func (p *Plugin) BeforeAgentCompact() *agentHookBuilder[compact.Input, compact.Patch] {
	return registerAgentHook[compact.Input, compact.Patch](&p.scope, agentHookBeforeCompact)
}

// BeforeAgentCompact starts registering a pre-compaction Agent hook in the subplugin's configuration scope.
//
//	sub.BeforeAgentCompact().Optional().Handle(func(c *sdk.AgentHookContext, in compact.Input) (compact.Patch, error) {
//		return compact.Patch{AppendFocus: "Keep open questions."}, nil
//	})
//
// See [Plugin.BeforeAgentCompact] for more examples.
func (s *SubPlugin) BeforeAgentCompact() *agentHookBuilder[compact.Input, compact.Patch] {
	return registerAgentHook[compact.Input, compact.Patch](&s.scope, agentHookBeforeCompact)
}

// OnAgentResponse starts registering a read-only observer for each completed model response.
//
//	p.OnAgentResponse().Handle(func(c *sdk.AgentHookContext, out hook.ResponseOutcome) error {
//		slog.Info("The model response finished.", "request_id", out.Meta.RequestID)
//		return nil
//	})
//
// See [AI Hook].
//
// [AI Hook]: https://alonabot.github.io/en/docs/advanced/agent-hooks
func (p *Plugin) OnAgentResponse() *agentObserverBuilder[hook.ResponseOutcome] {
	return registerAgentObserver[hook.ResponseOutcome](&p.scope, agentHookOnResponse)
}

// OnAgentResponse starts registering a model-response Agent observer in the subplugin's configuration scope.
//
//	sub.OnAgentResponse().Handle(func(c *sdk.AgentHookContext, out hook.ResponseOutcome) error {
//		slog.Info("The model response finished.", "request_id", out.Meta.RequestID)
//		return nil
//	})
//
// See [Plugin.OnAgentResponse] for more examples.
func (s *SubPlugin) OnAgentResponse() *agentObserverBuilder[hook.ResponseOutcome] {
	return registerAgentObserver[hook.ResponseOutcome](&s.scope, agentHookOnResponse)
}

// AfterAgentRun starts registering a read-only observer invoked after an Agent run ends.
//
//	p.AfterAgentRun().Handle(func(c *sdk.AgentHookContext, out hook.RunOutcome) error {
//		slog.Info("The Agent run ended.", "run_id", out.Meta.RunID)
//		return nil
//	})
//
// See [AI Hook].
//
// [AI Hook]: https://alonabot.github.io/en/docs/advanced/agent-hooks
func (p *Plugin) AfterAgentRun() *agentObserverBuilder[hook.RunOutcome] {
	return registerAgentObserver[hook.RunOutcome](&p.scope, agentHookAfterRun)
}

// AfterAgentRun starts registering a post-run Agent observer in the subplugin's configuration scope.
//
//	sub.AfterAgentRun().Handle(func(c *sdk.AgentHookContext, out hook.RunOutcome) error {
//		slog.Info("The Agent run ended.", "run_id", out.Meta.RunID)
//		return nil
//	})
//
// See [Plugin.AfterAgentRun] for more examples.
func (s *SubPlugin) AfterAgentRun() *agentObserverBuilder[hook.RunOutcome] {
	return registerAgentObserver[hook.RunOutcome](&s.scope, agentHookAfterRun)
}

// AfterAgentCompact starts registering a read-only observer invoked after a compaction checkpoint is published.
//
//	p.AfterAgentCompact().Handle(func(c *sdk.AgentHookContext, out compact.Outcome) error {
//		slog.Info("The Agent published a checkpoint.", "removed_records", len(out.Records))
//		return nil
//	})
//
// See [AI Hook].
//
// [AI Hook]: https://alonabot.github.io/en/docs/advanced/agent-hooks
func (p *Plugin) AfterAgentCompact() *agentObserverBuilder[compact.Outcome] {
	return registerAgentObserver[compact.Outcome](&p.scope, agentHookAfterCompact)
}

// AfterAgentCompact starts registering a post-compaction Agent observer in the subplugin's configuration scope.
//
//	sub.AfterAgentCompact().Handle(func(c *sdk.AgentHookContext, out compact.Outcome) error {
//		slog.Info("The Agent published a checkpoint.", "removed_records", len(out.Records))
//		return nil
//	})
//
// See [Plugin.AfterAgentCompact] for more examples.
func (s *SubPlugin) AfterAgentCompact() *agentObserverBuilder[compact.Outcome] {
	return registerAgentObserver[compact.Outcome](&s.scope, agentHookAfterCompact)
}

// registerAgentHook binds a modifying hook with fixed service access and default stage name.
func registerAgentHook[In, Out any](scope *pluginScope, stage string) *agentHookBuilder[In, Out] {
	return &agentHookBuilder[In, Out]{service: registerAgentService[In, Out](scope, stage)}
}

// registerAgentService grants the Agent access and permits controlled reentry by default.
func registerAgentService[In, Out any](scope *pluginScope, stage string) *rpcBuilder[In, Out] {
	s := registerRPC(scope, rpc.JSON[In, Out]("/"+stage)).Permission(caller.ID("@agent")).Reentrant()
	s.builder.Stage = stage
	s.builder.SupportsID = true
	return s
}

// registerAgentObserver binds the observer to its typed RPC descriptor and default stage name.
func registerAgentObserver[In any](scope *pluginScope, stage string) *agentObserverBuilder[In] {
	return &agentObserverBuilder[In]{service: registerAgentService[In, hook.Observed](scope, stage)}
}

// setAgentServiceID records an explicit phase-scoped suffix or clears Name so collection rejects empty IDs.
func setAgentServiceID(b *serviceRegistration, id string) {
	b.IDSet = true
	if id == "" {
		b.Name = ""
		return
	}
	b.Name = b.Stage + "." + id
}

// agentHookBuilder configures a modifying hook with fixed service access.
type agentHookBuilder[In, Out any] struct {
	service *rpcBuilder[In, Out]
}

// ID appends a phase-scoped suffix to the default hook service name so multiple hooks in the same phase can coexist.
//
//	p.BeforeAgentRequest().ID("citations").Handle(func(c *sdk.AgentHookContext, in hook.RequestInput) (hook.RequestPatch, error) {
//		return hook.RequestPatch{}, nil
//	})
//
// id must be nonempty and contain only lowercase ASCII letters, digits, underscores and dots.
// The full service name (including the stage prefix) can be at most 64 bytes.
func (b *agentHookBuilder[In, Out]) ID(id string) *agentHookBuilder[In, Out] {
	b.service.checkChange()
	setAgentServiceID(b.service.builder, id)
	return b
}

// Priority sets the hook order, with lower values first.
//
//	p.BeforeAgentRun().Priority(10).Handle(func(c *sdk.AgentHookContext, in hook.RunInput) (hook.RunPatch, error) {
//		return hook.RunPatch{}, nil
//	})
func (b *agentHookBuilder[In, Out]) Priority(priority int32) *agentHookBuilder[In, Out] {
	b.service.Priority(priority)
	return b
}

// Optional lets the Agent skip the hook on a call-level error.
//
//	p.BeforeAgentRun().Optional().Handle(func(c *sdk.AgentHookContext, in hook.RunInput) (hook.RunPatch, error) {
//		return hook.RunPatch{}, nil
//	})
func (b *agentHookBuilder[In, Out]) Optional() *agentHookBuilder[In, Out] {
	b.service.Optional()
	return b
}

// Handle binds the typed callback for this hook.
//
//	p.BeforeAgentRun().Handle(func(c *sdk.AgentHookContext, in hook.RunInput) (hook.RunPatch, error) {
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

// ID appends a phase-scoped suffix to the default observer service name so multiple observers in the same phase can coexist.
//
//	p.AfterAgentRun().ID("audit").Handle(func(c *sdk.AgentHookContext, out hook.RunOutcome) error {
//		slog.Info("The Agent run ended.", "run_id", out.Meta.RunID)
//		return nil
//	})
//
// id must be nonempty and contain only lowercase ASCII letters, digits, underscores and dots.
// The full service name (including the stage prefix) can be at most 64 bytes.
func (b *agentObserverBuilder[In]) ID(id string) *agentObserverBuilder[In] {
	b.service.checkChange()
	setAgentServiceID(b.service.builder, id)
	return b
}

// Priority sets observer order, with lower values first.
//
//	p.AfterAgentRun().Priority(10).Handle(func(c *sdk.AgentHookContext, out hook.RunOutcome) error {
//		return nil
//	})
func (b *agentObserverBuilder[In]) Priority(priority int32) *agentObserverBuilder[In] {
	b.service.Priority(priority)
	return b
}

// Optional marks the service optional for discovery.
//
//	p.AfterAgentRun().Optional().Handle(func(c *sdk.AgentHookContext, out hook.RunOutcome) error {
//		return nil
//	})
func (b *agentObserverBuilder[In]) Optional() *agentObserverBuilder[In] {
	b.service.Optional()
	return b
}

// Handle binds the callback. The Agent logs execution errors and continues to the next observer.
//
//	p.AfterAgentRun().Handle(func(c *sdk.AgentHookContext, out hook.RunOutcome) error {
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
