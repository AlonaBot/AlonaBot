package agent

import (
	"context"

	"github.com/AlonaBot/AlonaBot/sdk/ai/llm"
	"github.com/AlonaBot/AlonaBot/sdk/rpc"
)

// ContextRequest selects the conversation to read.
//
//	request := agent.ContextRequest{Session: session}
//
// An empty Session inherits the caller's chat. Scheduled jobs must supply
// the chat SID. The Agent checks plugin access for either form.
//
// With member_sessions enabled, the Agent isolates history and summaries by
// member. It takes the member identity from the trusted call context; plugins
// cannot specify it. With only a group SID, a background job receives
// empty Summary and RecentMessages. See [Services].
//
// [Services]: https://alonabot.github.io/en/docs/advanced/services
type ContextRequest struct {
	Session string `json:"session,omitempty"`
}

// Context describes the persona, conversation history and model for a session.
//
//	agentContext, err := agent.GetContext(ctx, request)
//
// See [Services].
//
// [Services]: https://alonabot.github.io/en/docs/advanced/services
type Context struct {
	PersonaName     string        `json:"persona_name"` // Stable persona identifier.
	PersonaPrompt   string        `json:"persona_prompt"`
	Summary         string        `json:"summary"` // Compressed earlier dialogue.
	RecentMessages  []llm.Message `json:"recent_messages"`
	ConfiguredModel string        `json:"configured_model"`
	LastUsedModel   string        `json:"last_used_model"`  // Empty before the first model call.
	ReasoningEffort string        `json:"reasoning_effort"` // Empty when unknown.
}

// ContextService binds the Agent context service to its JSON types.
//
//	agentContext, err := agent.ContextService.Call(ctx, request)
//
// The request and errors follow [GetContext]. See [Services].
//
// [Services]: https://alonabot.github.io/en/docs/advanced/services
var ContextService = rpc.JSON[ContextRequest, Context]("@agent/agent.context.v2")

// GetContext reads the persona, history, and model details of a session
// without starting a run or writing history.
//
//	agentContext, err := agent.GetContext(ctx, agent.ContextRequest{})
//
// Pass the event context as ctx or set request.Session for a scheduled job.
// The Agent returns errcode.PermissionDenied for plugins excluded by
// hook_allowed_plugins (default ["*"]). RPC errors propagate unchanged.
// See [Services].
//
// [Services]: https://alonabot.github.io/en/docs/advanced/services
func GetContext(ctx context.Context, request ContextRequest) (Context, error) {
	return ContextService.Call(ctx, request)
}
