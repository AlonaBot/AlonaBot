package hook

import "github.com/AlonaBot/AlonaBot/sdk/rpc"

// BeforeRun declares the hook that edits the initial run input.
//
//	p.AgentHook(hook.BeforeRun, "initialize").Handle(func(c *sdk.AgentHookContext, in hook.RunInput) (hook.RunPatch, error) {
//		return hook.RunPatch{}, nil
//	})
//
// Register during plugin construction with a nonempty, stable id.
func BeforeRun(id string) rpc.Method[RunInput, RunPatch] {
	return rpc.JSON[RunInput, RunPatch](localTarget("agent.hook.beforerun", id))
}

// BeforeRequest declares the hook that edits a model request before it is sent.
//
//	p.AgentHook(hook.BeforeRequest, "request").Handle(func(c *sdk.AgentHookContext, in hook.RequestInput) (hook.RequestPatch, error) {
//		return hook.RequestPatch{Persona: new("Answer briefly.")}, nil
//	})
//
// Register during plugin construction with a nonempty, stable id.
func BeforeRequest(id string) rpc.Method[RequestInput, RequestPatch] {
	return rpc.JSON[RequestInput, RequestPatch](localTarget("agent.hook.beforerequest", id))
}

// RewriteResponse declares the hook that edits the text of a completed model response.
//
//	p.AgentHook(hook.RewriteResponse, "response").Handle(func(c *sdk.AgentHookContext, in hook.ResponseInput) (hook.ResponsePatch, error) {
//		return hook.ResponsePatch{Text: new(strings.TrimSpace(in.Response.Text))}, nil
//	})
//
// Register during plugin construction with a nonempty, stable id.
func RewriteResponse(id string) rpc.Method[ResponseInput, ResponsePatch] {
	return rpc.JSON[ResponseInput, ResponsePatch](localTarget("agent.hook.rewriteresponse", id))
}

// RewriteStream declares the hook that rewrites streamed text before delivery.
//
//	p.AgentHook(hook.RewriteStream, "stream").Handle(func(c *sdk.AgentHookContext, in hook.StreamInput) (hook.StreamPatch, error) {
//		return hook.StreamPatch{Texts: []string{strings.ToUpper(in.Text)}}, nil
//	})
//
// Register during plugin construction with a nonempty, stable id.
func RewriteStream(id string) rpc.Method[StreamInput, StreamPatch] {
	return rpc.JSON[StreamInput, StreamPatch](localTarget("agent.hook.rewritestream", id))
}

// BeforeToolCall declares the hook that edits tool arguments before validation and execution.
//
//	p.AgentHook(hook.BeforeToolCall, "arguments").Handle(func(c *sdk.AgentHookContext, in hook.ToolCallInput) (hook.ToolCallPatch, error) {
//		return hook.ToolCallPatch{}, nil
//	})
//
// Register during plugin construction with a nonempty, stable id.
func BeforeToolCall(id string) rpc.Method[ToolCallInput, ToolCallPatch] {
	return rpc.JSON[ToolCallInput, ToolCallPatch](localTarget("agent.hook.beforetoolcall", id))
}

// AfterToolCall declares the hook that edits the tool result text shown to the model.
//
//	p.AgentHook(hook.AfterToolCall, "tool_result").Handle(func(c *sdk.AgentHookContext, in hook.ToolResultInput) (hook.ToolResultPatch, error) {
//		return hook.ToolResultPatch{Text: new(strings.TrimSpace(in.Result.Text))}, nil
//	})
//
// Register during plugin construction with a nonempty, stable id.
func AfterToolCall(id string) rpc.Method[ToolResultInput, ToolResultPatch] {
	return rpc.JSON[ToolResultInput, ToolResultPatch](localTarget("agent.hook.aftertoolcall", id))
}

// OnResponse declares the hook that observes the response, including partial results and errors.
//
//	p.AgentObserver(hook.OnResponse, "response").Handle(func(c *sdk.AgentHookContext, out hook.ResponseOutcome) error {
//		c.Logger().Info("The model response was processed.", "stop_reason", out.Response.StopReason)
//		return nil
//	})
//
// Register during plugin construction with a nonempty, stable id.
func OnResponse(id string) rpc.Method[ResponseOutcome, Observed] {
	return rpc.JSON[ResponseOutcome, Observed](localTarget("agent.hook.onresponse", id))
}

// AfterRun declares the hook that observes the outcome of a run.
//
//	p.AgentObserver(hook.AfterRun, "run").Handle(func(c *sdk.AgentHookContext, out hook.RunOutcome) error {
//		c.Logger().Info("The Agent run ended.", "run_id", out.Meta.RunID)
//		return nil
//	})
//
// Register during plugin construction with a nonempty, stable id.
func AfterRun(id string) rpc.Method[RunOutcome, Observed] {
	return rpc.JSON[RunOutcome, Observed](localTarget("agent.hook.afterrun", id))
}

// BeforeCompact declares a required focus contributor. Optional skips call errors.
//
//	p.AgentHook(hook.BeforeCompact, "memory").Optional().Handle(func(c *sdk.AgentHookContext, in hook.CompactInput) (hook.CompactPatch, error) {
//		return hook.CompactPatch{AppendFocus: "Keep open questions."}, nil
//	})
//
// Register with a stable, nonempty id. See [AI Hook].
//
// [AI Hook]: https://alonabot.github.io/en/docs/advanced/hooks#ai-hook
func BeforeCompact(id string) rpc.Method[CompactInput, CompactPatch] {
	return rpc.JSON[CompactInput, CompactPatch](localTarget("agent.hook.beforecompact", id))
}

// AfterCompact observes a published checkpoint. Observer errors leave it intact.
//
//	p.AgentObserver(hook.AfterCompact, "memory").Handle(func(c *sdk.AgentHookContext, out hook.CompactOutcome) error {
//		c.Logger().Info("The Agent published a checkpoint.", "removed_records", len(out.Records))
//		return nil
//	})
//
// Register with a stable, nonempty id. See [AI Hook].
//
// [AI Hook]: https://alonabot.github.io/en/docs/advanced/hooks#ai-hook
func AfterCompact(id string) rpc.Method[CompactOutcome, Observed] {
	return rpc.JSON[CompactOutcome, Observed](localTarget("agent.hook.aftercompact", id))
}

// localTarget joins a phase and ID as a local RPC target. An empty ID produces an invalid declaration.
func localTarget(stage, id string) string {
	if id == "" {
		return "/"
	}
	return "/" + stage + "." + id
}
