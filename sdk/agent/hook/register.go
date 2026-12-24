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
