// Package hook declares typed services for editing or observing Agent runs.
//
// Register a modifier with sdk.Plugin.AgentHook. Its handler accepts an
// *sdk.AgentHookContext and the hook input, and returns the patch and an error.
// Register an observer with sdk.Plugin.AgentObserver. Its handler accepts
// the context and outcome and returns only an error.
//
// Choose a stable ID containing lowercase letters, digits, underscores or
// dots. The full service name, including the hook prefix, can be at most
// 64 bytes. Invalid names fail registration.
//
// [Meta] links a hook input to its request or run. The Agent applies patches
// and manages the lifetime of [Injection] text.
//
// See [AI Hook].
//
// [AI Hook]: https://alonabot.github.io/en/docs/advanced/agent-hooks
package hook

import (
	"encoding/json"
	"strings"

	"github.com/AlonaBot/AlonaBot/sdk/agent"
	"github.com/AlonaBot/AlonaBot/sdk/ai/llm"
)

// Meta links a hook input to its run and request. RunID is empty for standalone generation and manual compaction. Iteration starts at 1 in a run.
type Meta struct {
	RunID     string `json:"run_id"`
	RequestID string `json:"request_id"`
	Iteration int    `json:"iteration"`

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

// Operation selects an injection update or removal.
type Operation string

const (
	// Upsert sets or replaces the text for a key.
	Upsert Operation = "upsert"
	// Delete removes the injection for a key.
	Delete Operation = "delete"
)

// InjectionChange changes an injection under the owner identity assigned by the Agent.
type InjectionChange struct {
	Op    Operation `json:"op"`
	Key   string    `json:"key"`
	Scope Scope     `json:"scope"`
	Text  string    `json:"text"`
}

// Injection holds active text and its authenticated owner.
type Injection struct {
	PluginID string `json:"plugin_id"`
	RouteID  string `json:"route_id"`
	Key      string `json:"key"`
	Scope    Scope  `json:"scope"`
	Text     string `json:"text"`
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

// Message holds message text, assistant tool calls or a tool result. Replay is read-only provider state.
type Message struct {
	Media      []MediaMetadata   `json:"media,omitempty"`
	Role       Role              `json:"role"`
	Text       string            `json:"text"`
	ToolCalls  []agent.ToolCall  `json:"tool_calls,omitempty"`
	ToolResult *agent.ToolResult `json:"tool_result,omitempty"`
	Replay     json.RawMessage   `json:"replay,omitempty"`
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

// RequestInput supplies the model request and its injections in the order seen by the model.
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

// SystemText joins the persona and nonempty injection texts in order with a blank line between them.
func (in RequestInput) SystemText() string {
	parts := []string{}
	if in.Request.Persona != "" {
		parts = append(parts, in.Request.Persona)
	}
	for _, injection := range in.Injections {
		if injection.Text != "" {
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
