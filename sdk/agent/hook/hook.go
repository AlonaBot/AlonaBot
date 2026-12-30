// Package hook declares typed payloads and patches for editing or observing Agent runs.
//
// Register hooks and observers through the phase-specific methods on
// sdk.Plugin and sdk.SubPlugin, such as BeforeAgentRun, BeforeAgentRequest,
// RewriteAgentResponse, RewriteAgentStream, BeforeAgentToolCall,
// AfterAgentToolCall, OnAgentResponse and AfterAgentRun.
//
// Each registration defaults to its phase service name and accepts an optional
// .ID suffix containing lowercase letters, digits, underscores or dots when a
// plugin registers multiple hooks in the same phase. The full service name,
// including the hook prefix, can be at most 64 bytes. Invalid names fail
// registration.
//
// [Meta] links a hook input to its request or run. The Agent applies patches
// and manages the lifetime of [Injection] text.
//
// The official Agent runs modifiers in ascending Priority order. An error
// stops the operation unless the modifier is Optional. Internal requests
// such as summarization and image description bypass these modifiers.
//
// See [AI Hook].
//
// [AI Hook]: https://alonabot.github.io/en/docs/advanced/agent-hooks
package hook

import (
	"encoding/json"
	"strings"

	"github.com/AlonaBot/AlonaBot/sdk/agent"
	"github.com/AlonaBot/AlonaBot/sdk/ai"
	"github.com/AlonaBot/AlonaBot/sdk/ai/llm"
)

// Meta links a hook input to its run and request. RunID is empty for standalone generation and manual compaction. Iteration starts at 1 in a run.
type Meta struct {
	InjectionPositions bool   `json:"injection_positions,omitempty"` // True when the Agent honors Turn and RequestEnd.
	RunID              string `json:"run_id"`
	RequestID          string `json:"request_id"`
	Iteration          int    `json:"iteration"`

	Session    string `json:"session,omitempty"`     // Chat SID, present for conversation turns and scheduled jobs.
	HistoryKey string `json:"history_key,omitempty"` // Agent history key, present for conversation turns.
	Persona    string `json:"persona,omitempty"`     // Persona name, empty for the built-in prompt.
}

// Scope sets how long injected text stays active.
type Scope string

const (
	// Request keeps an injection until the current model request ends.
	Request Scope = "request"
	// Run keeps an injection until the run ends.
	Run Scope = "run"
)

// Position selects where an injection appears, independently of its Scope.
type Position string

const (
	// System keeps instructions in the system prompt. The zero value has the same effect.
	System Position = "system"
	// Turn places reference material after the current input, before tool exchanges.
	Turn Position = "turn"
	// RequestEnd places live context after the latest tool results.
	RequestEnd Position = "request_end"
)

// Operation selects an injection update or removal.
type Operation string

const (
	// Upsert sets or replaces the text for a key.
	Upsert Operation = "upsert"
	// Delete removes the injection for a key.
	Delete Operation = "delete"
)

// InjectionChange changes an injection under the owner identity assigned by the Agent.
// Position is independent of Scope and does not participate in the key.
// Return reference material after the input on Agents with Meta.InjectionPositions:
//
//	change := hook.InjectionChange{Op: hook.Upsert, Scope: hook.Run, Key: "notes", Position: hook.Turn, Text: notes}
//	return hook.RunPatch{Injections: []hook.InjectionChange{change}}, nil
type InjectionChange struct {
	Position Position  `json:"position,omitempty"` // Omit for System. Check Meta.InjectionPositions before using other positions.
	Op       Operation `json:"op"`
	Key      string    `json:"key"`
	Scope    Scope     `json:"scope"`
	Text     string    `json:"text"`
}

// Injection holds active text and its authenticated owner.
type Injection struct {
	Position Position `json:"position,omitempty"` // Empty means System.
	PluginID string   `json:"plugin_id"`
	RouteID  string   `json:"route_id"`
	Key      string   `json:"key"`
	Scope    Scope    `json:"scope"`
	Text     string   `json:"text"`
}

// Role identifies a message role in a hook.
type Role string

const (
	// RoleUser carries user input.
	RoleUser Role = Role(llm.RoleUser)
	// RoleAssistant carries a model response or tool calls.
	RoleAssistant Role = Role(llm.RoleAssistant)
	// RoleTool carries a tool result.
	RoleTool Role = "tool"
)

// MediaMetadata describes an attachment without granting access to its contents.
type MediaMetadata struct {
	Modality string `json:"modality"`
	MIME     string `json:"mime"`
	Size     uint64 `json:"size,omitempty"`
	Filename string `json:"filename,omitempty"`
}

// Message holds message text, assistant tool calls or a tool result. Replay holds read-only provider state by call ID.
type Message struct {
	Content    []ai.Part                  `json:"content,omitempty"` // Ordered fragments with read-only media metadata.
	Media      []MediaMetadata            `json:"media,omitempty"`
	Role       Role                       `json:"role"`
	Text       string                     `json:"text"`
	ToolCalls  []agent.ToolCall           `json:"tool_calls,omitempty"`
	ToolResult *agent.ToolResult          `json:"tool_result,omitempty"`
	Replay     map[string]json.RawMessage `json:"replay,omitempty"`
}

// Tool describes an available tool and its JSON object input schema.
type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"input_schema"`
}

// RequestView holds the persona, messages and tools visible to the model for this request.
type RequestView struct {
	Persona         string    `json:"persona"` // Original persona prompt.
	Messages        []Message `json:"messages"`
	Model           string    `json:"model"`
	MaxOutputTokens int       `json:"max_output_tokens"`
	Tools           []Tool    `json:"tools"`
}

// TurnInput holds user input in the form saved in Agent history.
type TurnInput struct {
	Content []ai.Part       `json:"content,omitempty"` // Ordered input with media tokens removed.
	Media   []MediaMetadata `json:"media,omitempty"`
	Text    string          `json:"text"`
	Speaker string          `json:"speaker,omitempty"` // Speaker's user identifier.
	Message string          `json:"message,omitempty"` // Triggering message handle, empty for events without a message.
}

// Delivery holds the delivered text, message handles and any delivery failure.
type Delivery struct {
	Text     string         `json:"text"`
	Messages []string       `json:"messages,omitempty"` // Handles accepted by the platform, in send order.
	Failure  *agent.Failure `json:"failure,omitempty"`  // Non-nil when delivery was incomplete.
}

// RunInput supplies the initial run request, active injections and any user input.
// The Agent must omit media tokens when constructing Request for hooks.
type RunInput struct {
	Metadata   map[string]string `json:"metadata,omitempty"` // Plugin annotations from the turn, outside the model prompt.
	Meta       Meta              `json:"meta"`
	Request    agent.RunRequest  `json:"request"`
	Injections []Injection       `json:"injections"`
	Inputs     []TurnInput       `json:"inputs,omitempty"` // In arrival order, empty for a run without user input.
}

// RunRequestPatch replaces only the supplied fields before the tool loop starts.
// Nil fields preserve the original request. An empty tool selection disables tools.
type RunRequestPatch struct {
	Messages        *[]llm.Message       `json:"messages,omitempty"`
	System          *string              `json:"system,omitempty"`
	Model           *string              `json:"model,omitempty"`
	MaxOutputTokens *int                 `json:"max_output_tokens,omitempty"`
	Fallback        *bool                `json:"fallback,omitempty"`
	Tools           *agent.ToolSelection `json:"tools,omitempty"`
}

// RunPatch leaves pointer fields unchanged when nil. A non-nil pointer can replace a value with its zero value.
type RunPatch struct {
	Skip       bool              `json:"skip,omitempty"` // End a conversation turn silently before model execution.
	Request    *RunRequestPatch  `json:"request,omitempty"`
	Injections []InjectionChange `json:"injections"`
}

// RequestInput supplies the model request and its injections in stable order within each position.
// PluginID identifies each injection's owner, which chooses its Key.
type RequestInput struct {
	Meta       Meta        `json:"meta"`
	Request    RequestView `json:"request"`
	Injections []Injection `json:"injections"`
}

// Injection returns the first injection that matches both pluginID and key.
func (in RequestInput) Injection(pluginID, key string) (Injection, bool) {
	for _, injection := range in.Injections {
		if injection.PluginID == pluginID && injection.Key == key {
			return injection, true
		}
	}
	return Injection{}, false
}

// SystemText joins the persona and nonempty system injections in order with a blank line between them.
func (in RequestInput) SystemText() string {
	parts := []string{}
	if in.Request.Persona != "" {
		parts = append(parts, in.Request.Persona)
	}
	for _, injection := range in.Injections {
		if (injection.Position == "" || injection.Position == System) && injection.Text != "" {
			parts = append(parts, injection.Text)
		}
	}
	return strings.Join(parts, "\n\n")
}

// RequestPatch changes writable request fields while preserving provider replay state.
type RequestPatch struct {
	Persona         *string           `json:"persona,omitempty"` // When set, replaces the persona for this request only.
	Messages        *[]Message        `json:"messages,omitempty"`
	Model           *string           `json:"model,omitempty"`
	MaxOutputTokens *int              `json:"max_output_tokens,omitempty"`
	Tools           *[]Tool           `json:"tools,omitempty"`
	Injections      []InjectionChange `json:"injections"`
}

// ResponseInput supplies the model response in non-streaming mode.
type ResponseInput struct {
	Meta     Meta         `json:"meta"`
	Response llm.Response `json:"response"`
}

// ResponsePatch replaces response text and preserves the model and usage metadata.
type ResponsePatch struct {
	Text *string `json:"text,omitempty"`
}

// StreamPhase identifies a stage of streaming text transformation.
type StreamPhase string

const (
	// Start initializes state for this hook and request.
	Start StreamPhase = "start"
	// Delta presents merged text before delivery.
	Delta StreamPhase = "delta"
	// End lets the hook flush any remaining text.
	End StreamPhase = "end"
	// Abort lets the hook release state after a failed request.
	Abort StreamPhase = "abort"
)

// StreamInput supplies text and state scoped to this hook and RequestID. Abort carries Failure.
type StreamInput struct {
	Meta    Meta            `json:"meta"`
	Phase   StreamPhase     `json:"phase"`
	Text    string          `json:"text"`
	State   json.RawMessage `json:"state"`
	Failure *agent.Failure  `json:"failure,omitempty"`
}

// StreamPatch supplies zero or more output chunks. Nil State clears saved state.
type StreamPatch struct {
	Texts []string        `json:"texts"`
	State json.RawMessage `json:"state"`
}

// ToolCallInput supplies the complete tool call before execution.
type ToolCallInput struct {
	Meta Meta           `json:"meta"`
	Call agent.ToolCall `json:"call"`
}

// ToolCallPatch edits arguments or blocks execution. Combining Arguments with
// Block or setting Terminate without Block returns InvalidArgument.
type ToolCallPatch struct {
	Arguments *json.RawMessage `json:"arguments,omitempty"` // Replace the arguments for subsequent hooks and execution.
	Block     bool             `json:"block,omitempty"`     // Skip execution and report an error to the model.
	Reason    string           `json:"reason,omitempty"`    // Explain the block to the model.
	Terminate bool             `json:"terminate,omitempty"` // With Block, stop the batch and end the turn unless follow-up input is pending.
}

// ToolResultInput supplies the execution result and text visible to the model.
type ToolResultInput struct {
	Meta   Meta             `json:"meta"`
	Result agent.ToolResult `json:"result"`
}

// ToolResultPatch replaces the text shown to the model and used in history summaries.
type ToolResultPatch struct {
	Text *string `json:"text,omitempty"`
}

// ResponseOutcome holds the model response, including partial output and an error if present.
type ResponseOutcome struct {
	Meta     Meta           `json:"meta"`
	Response llm.Response   `json:"response"`
	Failure  *agent.Failure `json:"failure,omitempty"`
}

// RunOutcome holds confirmed run steps, delivery records and any run error.
type RunOutcome struct {
	Meta           Meta            `json:"meta"`
	Result         agent.RunResult `json:"result"`
	Failure        *agent.Failure  `json:"failure,omitempty"`
	Inputs         []TurnInput     `json:"inputs,omitempty"`     // Same input as [RunInput.Inputs].
	Deliveries     []Delivery      `json:"deliveries,omitempty"` // In delivery order, empty when nothing was delivered.
	Skipped        bool            `json:"skipped,omitempty"`    // True when BeforeRun returns RunPatch{Skip: true}; HistoryWritten is then false.
	HistoryWritten bool            `json:"history_written"`      // Reports whether this turn was saved in Agent history.
}

// Observed acknowledges a completed observer call.
type Observed struct{}

const orderedContentVersion = 2

// SchemaVersion identifies the ordered content contract for RunInput.
func (RunInput) SchemaVersion() uint32 { return orderedContentVersion }

// SchemaVersion identifies the ordered content contract for RunPatch.
func (RunPatch) SchemaVersion() uint32 { return orderedContentVersion }

// SchemaVersion identifies the ordered content contract for RequestInput.
func (RequestInput) SchemaVersion() uint32 { return orderedContentVersion }

// SchemaVersion identifies the ordered content contract for RequestPatch.
func (RequestPatch) SchemaVersion() uint32 { return orderedContentVersion }

// SchemaVersion identifies the ordered content contract for ResponseInput.
func (ResponseInput) SchemaVersion() uint32 { return orderedContentVersion }

// SchemaVersion identifies the ordered content contract for ResponseOutcome.
func (ResponseOutcome) SchemaVersion() uint32 { return orderedContentVersion }

// SchemaVersion identifies the ordered content contract for RunOutcome.
func (RunOutcome) SchemaVersion() uint32 { return orderedContentVersion }
