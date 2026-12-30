// Package llm calls the installed Agent for model services.
//
// [Generate] returns ordered content, [GenerateStream] delivers each part as it
// arrives. Core resolves [ai.AgentTarget] to the installed Agent. See [Generate text].
//
// [Generate text]: https://alonabot.github.io/en/docs/advanced/llm#generate-text
package llm

import (
	"context"
	"fmt"
	"slices"

	"github.com/AlonaBot/AlonaBot/sdk/ai"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	"github.com/AlonaBot/AlonaBot/sdk/rpc"
)

// ServiceName names the Agent generation service.
const ServiceName = "ai.generate.v2"

// Role identifies the speaker in a generation message.
type Role string

const (
	// RoleUser marks user input.
	RoleUser Role = "user"
	// RoleAssistant marks previous model output.
	RoleAssistant Role = "assistant"
)

// Message preserves the order of text and media for one speaker.
type Message struct {
	Role    Role      `json:"role"`
	Content []ai.Part `json:"content"`
}

// Content accepts text, explicit parts or a chat message.
type Content interface {
	string | []ai.Part | message.Chain
}

// User builds a user message.
func User[T Content](input T) Message { return Message{Role: RoleUser, Content: parts(input)} }

// Assistant builds a previous assistant message.
func Assistant[T Content](input T) Message {
	return Message{Role: RoleAssistant, Content: parts(input)}
}

func parts(input any) []ai.Part {
	switch v := input.(type) {
	case string:
		return []ai.Part{ai.Text(v)}
	case message.Chain:
		return ai.Parts(v)
	default:
		return input.([]ai.Part)
	}
}

// Text returns all text in message order.
func (m Message) Text() string { return ai.PlainText(m.Content) }

// Media returns media references in message order.
func (m Message) Media() []ai.MediaPart {
	var refs []ai.MediaPart
	for _, p := range m.Content {
		if p.Media != nil {
			refs = append(refs, *p.Media)
		}
	}
	return refs
}

// Request supplies the messages and options for one generation. Messages must be nonempty.
type Request struct {
	Messages        []Message `json:"messages"`
	System          string    `json:"system,omitempty"`
	Model           string    `json:"model,omitempty"`             // Empty uses the Agent's chat_model.
	MaxOutputTokens int       `json:"max_output_tokens,omitempty"` // Zero uses the selected model's configured limit.
	// Fallback lets the Agent try its fallback models after an explicit Model fails.
	// An empty Model always uses the Agent's fallback chain.
	Fallback bool `json:"fallback,omitempty"`
}

// Response holds generated content, the chosen model and any usage reported by the provider.
// InputTokens and OutputTokens are totals; ReasoningTokens is part of OutputTokens,
// and CacheReadTokens and CacheWriteTokens are part of InputTokens. A nil field means
// the provider omitted that value, while a reported zero is preserved.
type Response struct {
	Content    []ai.Part `json:"content"`
	StopReason string    `json:"stop_reason,omitempty"` // Provider stop reason, passed through unchanged.
	Model      string    `json:"model"`                 // Name of the model configuration used.
	ai.Usage
}

// Text returns the text fragments in order.
func (r Response) Text() string { return ai.PlainText(r.Content) }

// Chain returns the complete output for c.Send.
func (r Response) Chain() message.Chain { return ai.Chain(r.Content) }

// GenerateService binds the input and output types of the Agent generation service.
var GenerateService = rpc.JSON[Request, Response](ai.AgentTarget + "/" + ServiceName)

// Delta carries one part with a sequence number starting at zero for each request.
type Delta struct {
	RequestID string  `json:"request_id"`
	Sequence  uint64  `json:"sequence"`
	Part      ai.Part `json:"part"`
}

// GenerateStreamService binds the input, delta and result types of streaming generation.
var GenerateStreamService = rpc.StreamJSON[Request, Delta, Response](ai.AgentTarget + "/" + ServiceName + ".stream")

// Validate checks the message count, roles and output token limit.
//
//	err := llm.Validate(req)
//
// At least one message is required. Roles must be RoleUser or RoleAssistant and
// MaxOutputTokens must be nonnegative. Each attachment requires a token and MIME type.
// Any violation returns [errcode.InvalidArgument].
//
// See [Generate text].
//
// [Generate text]: https://alonabot.github.io/en/docs/advanced/llm#generate-text
func Validate(req Request) error {
	if len(req.Messages) == 0 {
		return errcode.InvalidArgument.New("messages must not be empty")
	}
	if req.MaxOutputTokens < 0 {
		return errcode.InvalidArgument.New("max_output_tokens must not be negative")
	}
	for _, msg := range req.Messages {
		if msg.Role != RoleUser && msg.Role != RoleAssistant {
			return errcode.InvalidArgument.Errorf("invalid message role %q", msg.Role)
		}
		if err := ai.Validate(msg.Content); err != nil {
			return err
		}
	}
	return nil
}

// Prepare resolves SDK inputs and shares media without changing caller-owned tokens.
func Prepare(ctx context.Context, req Request) (Request, error) {
	req.Messages = slices.Clone(req.Messages)
	for i, m := range req.Messages {
		content, err := ai.Resolve(ctx, m.Content)
		if err != nil {
			return Request{}, fmt.Errorf("message %d: %w", i, err)
		}
		req.Messages[i].Content = content
	}
	if err := Validate(req); err != nil {
		return Request{}, err
	}
	for i, m := range req.Messages {
		content, err := ai.Grant(ctx, m.Content)
		if err != nil {
			return Request{}, fmt.Errorf("message %d: %w", i, err)
		}
		req.Messages[i].Content = content
	}
	return req, nil
}

// Input accepts a single user message or an explicit conversation.
type Input interface{ Content | Request }

func request[T Input](input T) Request {
	if req, ok := any(input).(Request); ok {
		return req
	}
	return Request{Messages: []Message{{Role: RoleUser, Content: parts(input)}}}
}

// Generate returns ordered content from the Agent.
//
// Ask for a single response using the default model.
//
//	response, err := llm.Generate(ctx, llm.Request{
//		Messages: []llm.Message{llm.User("Summarize this report:\n" + report)},
//	})
//	if err != nil {
//		return err
//	}
//	return c.Reply(response.Text())
//
// Continue a conversation with a system instruction and an output budget.
//
//	response, err := llm.Generate(ctx, llm.Request{
//		System: "Answer in complete sentences.", MaxOutputTokens: 128,
//		Messages: history,
//	})
//	if err != nil {
//		return err
//	}
//	return c.Reply(response.Text())
//
// The request must pass [Validate]. Pass a handler context to preserve its
// caller identity and deadline. A service error may accompany a partial
// response. See [Generate text].
//
// [Generate text]: https://alonabot.github.io/en/docs/advanced/llm#generate-text
func Generate[T Input](ctx context.Context, input T) (Response, error) {
	req, err := Prepare(ctx, request(input))
	if err != nil {
		return Response{}, err
	}
	return GenerateService.Call(ctx, req)
}

// GenerateStream passes content parts to onDelta in sequence and returns the final response.
//
//	response, err := llm.GenerateStream(ctx, req, func(delta llm.Delta) error {
//		_, err := io.WriteString(out, delta.Part.Text)
//		return err
//	})
//
// The request must pass [Validate]. A nil onDelta returns [errcode.InvalidArgument].
// A callback error cancels the call. If the stream call fails, Content contains
// only the chunks accepted by onDelta. If the stream call succeeds but its
// final Content differs from those chunks, GenerateStream preserves the service
// response and returns [errcode.Internal].
//
// See [Generate text].
//
// [Generate text]: https://alonabot.github.io/en/docs/advanced/llm#generate-text
func GenerateStream[T Input](ctx context.Context, input T, onDelta func(Delta) error) (Response, error) {
	if onDelta == nil {
		return Response{}, errcode.InvalidArgument.New("stream callback is nil")
	}
	req, err := Prepare(ctx, request(input))
	if err != nil {
		return Response{}, err
	}
	var delivered []ai.Part
	var id string
	response, err := GenerateStreamService.Call(ctx, req, func(delta Delta) error {
		if delta.RequestID == "" || delta.Sequence != uint64(len(delivered)) || id != "" && id != delta.RequestID {
			return errcode.ProtocolError.New("invalid generation stream order")
		}
		id = delta.RequestID
		if err := ai.Validate([]ai.Part{delta.Part}); err != nil {
			return err
		}
		part := delta.Part.Clone()
		if err := onDelta(delta); err != nil {
			return err
		}
		delivered = append(delivered, part)
		return nil
	})
	if err != nil {
		response.Content = ai.Coalesce(delivered)
		return response, err
	}
	if !ai.Equal(response.Content, delivered) {
		return response, errcode.Internal.New("stream response content differs from delivered deltas")
	}
	return response, nil
}
