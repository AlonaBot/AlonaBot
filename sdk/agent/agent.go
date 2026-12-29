// Package agent runs the installed Agent's model and tool loop.
//
// Use turn.Run in sdk/agent/turn for a conversation with automatic delivery.
// Use [Run] for a final result or [RunStream] to receive text and tool events as
// they arrive. Use [llm.Generate] to generate text without a tool loop. See [Tool loop].
//
// [Tool loop]: https://alonabot.github.io/en/docs/advanced/agent-sdk#tool-loop
package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/AlonaBot/AlonaBot/sdk/ai"
	"github.com/AlonaBot/AlonaBot/sdk/ai/llm"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/media"
	"github.com/AlonaBot/AlonaBot/sdk/rpc"
)

// ToolSelection lists full tool names in plugin_id/name form. Empty Names disables tools.
type ToolSelection struct {
	Names []string `json:"names"`
}

// RunRequest supplies model input and tool selection. Nil Tools uses the tools available to the Agent.
type RunRequest struct {
	Input llm.Request    `json:"input"`
	Tools *ToolSelection `json:"tools,omitempty"`
}

// Failure carries an error code and message across a service boundary.
type Failure struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// ToolCall carries the tool name, call ID and JSON object arguments used for execution.
type ToolCall struct {
	Name      string          `json:"name"`
	CallID    string          `json:"call_id"`
	Arguments json.RawMessage `json:"arguments"`
}

// ToolResult holds the raw result, the text shown to the model and any execution error.
type ToolResult struct {
	Call    ToolCall        `json:"call"`
	Raw     json.RawMessage `json:"raw"`
	Text    string          `json:"text"`
	Failure *Failure        `json:"failure,omitempty"`
}

// StepPhase identifies the phase of the tool loop that produced a run step.
type StepPhase string

const (
	// ModelStep identifies a model response.
	ModelStep StepPhase = "model"
	// ToolStep identifies a tool execution.
	ToolStep StepPhase = "tool"
)

// RunStep holds either Model or Tool, as indicated by Kind. RequestID identifies the associated model request.
type RunStep struct {
	Kind      StepPhase     `json:"kind"`
	RequestID string        `json:"request_id"`
	Model     *llm.Response `json:"model,omitempty"`
	Tool      *ToolResult   `json:"tool,omitempty"`
}

// RunResult holds steps in execution order and output text. Token totals are present only when every request reports the corresponding usage.
// InputTokens and OutputTokens are totals; ReasoningTokens is part of OutputTokens,
// and CacheReadTokens and CacheWriteTokens are part of InputTokens.
type RunResult struct {
	RunID            string    `json:"run_id"`
	Text             string    `json:"text"` // Excludes undelivered text invalidated by Steer. That text remains in Steps.
	Steps            []RunStep `json:"steps"`
	InputTokens      *int      `json:"input_tokens,omitempty"`
	OutputTokens     *int      `json:"output_tokens,omitempty"`
	ReasoningTokens  *int      `json:"reasoning_tokens,omitempty"`   // Part of OutputTokens. Nil when omitted.
	CacheReadTokens  *int      `json:"cache_read_tokens,omitempty"`  // Part of InputTokens. Nil when omitted.
	CacheWriteTokens *int      `json:"cache_write_tokens,omitempty"` // Part of InputTokens. Nil when omitted.
}

// EventName names a streamed event and determines its payload.
type EventName string

const (
	// TextDelta carries a piece of model text.
	TextDelta EventName = "text_delta"
	// ToolStarted carries the arguments about to be passed to a tool.
	ToolStarted EventName = "tool_started"
	// ToolFinished carries the tool result and any execution error.
	ToolFinished EventName = "tool_finished"
)

// RunEvent carries the payload indicated by Kind. Sequence starts at zero for each run.
type RunEvent struct {
	RunID     string      `json:"run_id"`
	RequestID string      `json:"request_id"`
	Sequence  uint64      `json:"sequence"`
	Kind      EventName   `json:"kind"`
	Text      string      `json:"text,omitempty"`
	Call      *ToolCall   `json:"call,omitempty"`
	Result    *ToolResult `json:"result,omitempty"`
}

// RunService binds the request and result types of the Agent tool loop.
var RunService = rpc.JSON[RunRequest, RunResult]("@agent/agent.run")

// RunStreamService binds the same loop's request, events and final result.
var RunStreamService = rpc.StreamJSON[RunRequest, RunEvent, RunResult]("@agent/agent.run.stream")

// Run calls the Agent and returns its model text and tool steps.
//
// Use the tools available to the Agent.
//
//	result, err := agent.Run(ctx, agent.RunRequest{Input: request})
//	if err != nil {
//		return err
//	}
//	return c.Reply(result.Text)
//
// Limit the run to the tools needed for the request.
//
//	result, err := agent.Run(ctx, agent.RunRequest{
//		Input: request, Tools: &agent.ToolSelection{Names: []string{"weather/lookup"}},
//	})
//	if err != nil {
//		return err
//	}
//	return c.Reply(result.Text)
//
// Input must pass [llm.Validate]. Pass a handler context to retain its caller
// identity and deadline. A service error may accompany a partial result.
//
// See [Tool loop].
//
// [Tool loop]: https://alonabot.github.io/en/docs/advanced/agent-sdk#tool-loop
func Run(ctx context.Context, req RunRequest) (RunResult, error) {
	if err := llm.Validate(req.Input); err != nil {
		return RunResult{}, err
	}
	var err error
	req.Input.Messages, err = grantMedia(ctx, req.Input.Messages)
	if err != nil {
		return RunResult{}, err
	}
	return RunService.Call(ctx, req)
}

// RunStream delivers events in order and returns the run result.
//
//	result, err := agent.RunStream(ctx, req, func(event agent.RunEvent) error {
//		if event.Kind == agent.TextDelta {
//			fmt.Print(event.Text)
//		}
//		return nil
//	})
//
// Input must pass [llm.Validate]. A nil onEvent returns [errcode.InvalidArgument].
// A callback error cancels the call. If the stream call fails, Text contains
// only the deltas accepted by onEvent, and the steps may be partial.
// If the stream call succeeds but its final Text differs from those deltas,
// RunStream preserves the service response and returns [errcode.Internal].
//
// See [Tool loop].
//
// [Tool loop]: https://alonabot.github.io/en/docs/advanced/agent-sdk#tool-loop
func RunStream(ctx context.Context, req RunRequest, onEvent func(RunEvent) error) (RunResult, error) {
	if err := llm.Validate(req.Input); err != nil {
		return RunResult{}, err
	}
	if onEvent == nil {
		return RunResult{}, errcode.InvalidArgument.New("stream callback is nil")
	}

	var err error
	req.Input.Messages, err = grantMedia(ctx, req.Input.Messages)
	if err != nil {
		return RunResult{}, err
	}

	// 1. Track text and steps accepted by the callback for use if the call ends early.
	var delivered strings.Builder
	confirmed := RunResult{}
	response, err := RunStreamService.Call(ctx, req, func(event RunEvent) error {
		if err := onEvent(event); err != nil {
			return err
		}
		confirmed.RunID = event.RunID
		switch event.Kind {
		case TextDelta:
			delivered.WriteString(event.Text)
			last := len(confirmed.Steps) - 1
			if last >= 0 && confirmed.Steps[last].Kind == ModelStep && confirmed.Steps[last].RequestID == event.RequestID {
				confirmed.Steps[last].Model.Text += event.Text
			} else {
				confirmed.Steps = append(confirmed.Steps, RunStep{Kind: ModelStep, RequestID: event.RequestID, Model: &llm.Response{Text: event.Text}})
			}
		case ToolFinished:
			confirmed.Steps = append(confirmed.Steps, RunStep{Kind: ToolStep, RequestID: event.RequestID, Tool: event.Result})
		}
		return nil
	})

	// 2. Reconcile the final response with the events the callback received.
	if err != nil {
		if response.RunID == "" && len(response.Steps) == 0 {
			response = confirmed
		}
		response.Text = delivered.String()
		return response, err
	}
	if response.Text != delivered.String() {
		return response, errcode.Internal.New("run response text differs from delivered deltas")
	}
	return response, nil
}

// grantToken delegates one input reference to the installed Agent.
func grantToken(ctx context.Context, token string) (string, error) {
	return media.Grant(ctx, token, ai.AgentTarget)
}

// grantMedia replaces tokens on a private copy only when attachments are present.
func grantMedia(ctx context.Context, messages []llm.Message) ([]llm.Message, error) {
	var result []llm.Message
	for i, msg := range messages {
		if len(msg.Media) == 0 {
			continue
		}
		if result == nil {
			result = slices.Clone(messages)
		}
		result[i].Media = slices.Clone(msg.Media)
		for j, part := range msg.Media {
			token, err := grantToken(ctx, part.Token)
			if err != nil {
				return nil, fmt.Errorf("grant message %d media %d: %w", i, j, err)
			}
			result[i].Media[j].Token = token
		}
	}
	if result == nil {
		return messages, nil
	}
	return result, nil
}
