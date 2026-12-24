package hook

import "github.com/AlonaBot/AlonaBot/sdk/rpc"

// BeforeRun declares the hook that edits the initial run input.
//
//	p.AgentHook(hook.BeforeRun, "initialize").Handle(func(c *sdk.AgentHookContext, in hook.RunInput) (hook.RunPatch, error) {
//		return hook.RunPatch{Request: &hook.RunRequestPatch{Fallback: new(false)}}, nil
//	})
//
// Register during plugin construction with a nonempty, stable id. See [AI Hook].
//
// [AI Hook]: https://alonabot.github.io/en/docs/advanced/agent-hooks
func BeforeRun(id string) rpc.Method[RunInput, RunPatch] {
	return rpc.JSON[RunInput, RunPatch](localTarget("agent.hook.beforerun", id))
}

// BeforeRequest declares the hook that edits a model request before it is sent.
//
//	p.AgentHook(hook.BeforeRequest, "request").Handle(func(c *sdk.AgentHookContext, in hook.RequestInput) (hook.RequestPatch, error) {
//		return hook.RequestPatch{Persona: new("Answer briefly.")}, nil
//	})
//
// Register during plugin construction with a nonempty, stable id. See [AI Hook].
//
// [AI Hook]: https://alonabot.github.io/en/docs/advanced/agent-hooks
func BeforeRequest(id string) rpc.Method[RequestInput, RequestPatch] {
	return rpc.JSON[RequestInput, RequestPatch](localTarget("agent.hook.beforerequest", id))
}

// RewriteResponse edits only the text of a one-shot llm.Generate response
// before OnResponse. The model name and usage stay intact. For streaming
// requests use [RewriteStream].
//
//	p.AgentHook(hook.RewriteResponse, "trim").Handle(func(c *sdk.AgentHookContext, in hook.ResponseInput) (hook.ResponsePatch, error) {
//	    return hook.ResponsePatch{Text: new(strings.TrimSpace(in.Response.Text))}, nil
//	})
//
// Register during plugin construction with a nonempty, stable id. See [AI Hook].
//
// [AI Hook]: https://alonabot.github.io/en/docs/advanced/agent-hooks
func RewriteResponse(id string) rpc.Method[ResponseInput, ResponsePatch] {
	return rpc.JSON[ResponseInput, ResponsePatch](localTarget("agent.hook.rewriteresponse", id))
}

// RewriteStream edits body text in conversations, plugin turns, scheduled
// jobs, agent.Run and streaming LLM generation. Reasoning and tool calls
// bypass the hook. Each model request that produces text starts with Start,
// followed by Delta calls and End. The Agent merges model output before each
// Delta: once with the complete text where messages cannot be edited and in
// scheduled jobs, otherwise at once for the first text and then at most once
// per second. Remaining text is processed as soon as the model requests a tool
// or finishes. Failure, cancellation or interruption by follow-up input discards
// unprocessed text and triggers Abort instead of End. Abort output is ignored.
// The Agent stores State separately for each hook and RequestID.
// The next hook receives the joined Texts of the previous one as a single Delta,
// with text flushed at End included before its own End call. Empty output skips
// that Delta. All text reaches the recipient before tool execution. Suppressing
// all text ends the turn silently without an empty-response error.
//
//	p.AgentHook(hook.RewriteStream, "uppercase").Handle(func(c *sdk.AgentHookContext, in hook.StreamInput) (hook.StreamPatch, error) {
//	    if in.Phase == hook.Delta {
//	        return hook.StreamPatch{Texts: []string{strings.ToUpper(in.Text)}}, nil
//	    }
//	    return hook.StreamPatch{}, nil
//	})
//
// Register during plugin construction with a nonempty, stable id. See [AI Hook].
//
// [AI Hook]: https://alonabot.github.io/en/docs/advanced/agent-hooks
func RewriteStream(id string) rpc.Method[StreamInput, StreamPatch] {
	return rpc.JSON[StreamInput, StreamPatch](localTarget("agent.hook.rewritestream", id))
}

// BeforeToolCall intercepts every Agent tool call, including plugin tools,
// MCP tools, built-ins and platform actions. Deferred calls use the actual
// target. Hooks see earlier edits before argument validation, policy checks,
// user confirmation and execution. The first Block stops the hook chain.
// Blocked calls count toward the tool limit and expose an error with Reason
// to the model. Block with Terminate skips the rest of the batch immediately
// and ends the turn unless unprocessed follow-up input requires another request.
// See [ToolCallPatch] for invalid combinations.
//
//	p.AgentHook(hook.BeforeToolCall, "protect").Handle(func(c *sdk.AgentHookContext, in hook.ToolCallInput) (hook.ToolCallPatch, error) {
//	    if in.Call.Name == "files/delete" {
//	        return hook.ToolCallPatch{Block: true, Reason: "Files are read-only."}, nil
//	    }
//	    return hook.ToolCallPatch{}, nil
//	})
//
// Register during plugin construction with a nonempty, stable id. See [AI Hook].
//
// [AI Hook]: https://alonabot.github.io/en/docs/advanced/agent-hooks
func BeforeToolCall(id string) rpc.Method[ToolCallInput, ToolCallPatch] {
	return rpc.JSON[ToolCallInput, ToolCallPatch](localTarget("agent.hook.beforetoolcall", id))
}

// AfterToolCall runs after successful and failed executions, before the
// model receives the result. Blocked and skipped calls bypass it. Only the
// model-facing text and history summary change. Raw, Failure, delivery
// receipts, images and the termination flag stay intact. Execution traces
// retain the original result.
//
//	p.AgentHook(hook.AfterToolCall, "trim").Handle(func(c *sdk.AgentHookContext, in hook.ToolResultInput) (hook.ToolResultPatch, error) {
//	    return hook.ToolResultPatch{Text: new(strings.TrimSpace(in.Result.Text))}, nil
//	})
//
// Register during plugin construction with a nonempty, stable id. See [AI Hook].
//
// [AI Hook]: https://alonabot.github.io/en/docs/advanced/agent-hooks
func AfterToolCall(id string) rpc.Method[ToolResultInput, ToolResultPatch] {
	return rpc.JSON[ToolResultInput, ToolResultPatch](localTarget("agent.hook.aftertoolcall", id))
}

// OnResponse declares the hook that observes the response, including partial results and errors.
//
//	p.AgentObserver(hook.OnResponse, "response").Handle(func(c *sdk.AgentHookContext, out hook.ResponseOutcome) error {
//		slog.Info("The model response was processed.", "stop_reason", out.Response.StopReason)
//		return nil
//	})
//
// Register during plugin construction with a nonempty, stable id. See [AI Hook].
//
// [AI Hook]: https://alonabot.github.io/en/docs/advanced/agent-hooks
func OnResponse(id string) rpc.Method[ResponseOutcome, Observed] {
	return rpc.JSON[ResponseOutcome, Observed](localTarget("agent.hook.onresponse", id))
}

// AfterRun declares the hook that observes the outcome of a run.
//
//	p.AgentObserver(hook.AfterRun, "run").Handle(func(c *sdk.AgentHookContext, out hook.RunOutcome) error {
//		slog.Info("The Agent run ended.", "run_id", out.Meta.RunID)
//		return nil
//	})
//
// Register during plugin construction with a nonempty, stable id. See [AI Hook].
//
// [AI Hook]: https://alonabot.github.io/en/docs/advanced/agent-hooks
func AfterRun(id string) rpc.Method[RunOutcome, Observed] {
	return rpc.JSON[RunOutcome, Observed](localTarget("agent.hook.afterrun", id))
}

// localTarget joins a phase and ID as a local RPC target. An empty ID produces an invalid declaration.
func localTarget(stage, id string) string {
	if id == "" {
		return "/"
	}
	return "/" + stage + "." + id
}
