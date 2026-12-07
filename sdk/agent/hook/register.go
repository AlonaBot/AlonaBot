package hook

import "github.com/AlonaBot/AlonaBot/sdk/rpc"

// BeforeRun declares the hook that edits the initial run. Pass it to Plugin.AgentHook.
func BeforeRun(id string) rpc.Method[RunInput, RunPatch] {
	return rpc.JSON[RunInput, RunPatch](localTarget("agent.hook.beforerun", id))
}

// BeforeRequest declares the hook that edits a model request. Pass it to Plugin.AgentHook.
func BeforeRequest(id string) rpc.Method[RequestInput, RequestPatch] {
	return rpc.JSON[RequestInput, RequestPatch](localTarget("agent.hook.beforerequest", id))
}

// RewriteResponse declares the hook that edits a completed model response. Pass it to Plugin.AgentHook.
func RewriteResponse(id string) rpc.Method[ResponseInput, ResponsePatch] {
	return rpc.JSON[ResponseInput, ResponsePatch](localTarget("agent.hook.rewriteresponse", id))
}

// RewriteStream declares the hook that edits streamed text. Pass it to Plugin.AgentHook.
func RewriteStream(id string) rpc.Method[StreamInput, StreamPatch] {
	return rpc.JSON[StreamInput, StreamPatch](localTarget("agent.hook.rewritestream", id))
}

// BeforeToolCall declares the hook that edits tool arguments. Pass it to Plugin.AgentHook.
func BeforeToolCall(id string) rpc.Method[ToolCallInput, ToolCallPatch] {
	return rpc.JSON[ToolCallInput, ToolCallPatch](localTarget("agent.hook.beforetoolcall", id))
}

// AfterToolCall declares the hook that edits a tool result. Pass it to Plugin.AgentHook.
func AfterToolCall(id string) rpc.Method[ToolResultInput, ToolResultPatch] {
	return rpc.JSON[ToolResultInput, ToolResultPatch](localTarget("agent.hook.aftertoolcall", id))
}

// OnResponse declares the onresponse hook service.
func OnResponse(id string) rpc.Method[ResponseOutcome, Observed] {
	return rpc.JSON[ResponseOutcome, Observed](localTarget("agent.hook.onresponse", id))
}

// AfterRun declares the afterrun hook service.
func AfterRun(id string) rpc.Method[RunOutcome, Observed] {
	return rpc.JSON[RunOutcome, Observed](localTarget("agent.hook.afterrun", id))
}

// localTarget joins a phase and an ID. An empty ID fails RPC registration.
func localTarget(stage, id string) string {
	if id == "" {
		return "/"
	}
	return "/" + stage + "." + id
}
