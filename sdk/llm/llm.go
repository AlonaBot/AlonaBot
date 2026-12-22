// Package llm calls the installed Agent for model services.
//
// [Generate] returns a text response, [GenerateStream] delivers text as it
// arrives, and [Embed] turns input strings into vectors. Core resolves [AgentTarget]
// to the installed Agent. [Transcribe] and [Synthesize] convert between speech
// and text. [Rerank] orders documents by relevance and [Decide] answers named
// questions. See [Generate text] for text generation settings.
//
// [Generate text]: https://alonabot.github.io/en/docs/advanced/llm#generate-text
package llm

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/media"
	"github.com/AlonaBot/AlonaBot/sdk/rpc"
)

const (
	// ServiceName names the Agent text generation service.
	ServiceName = "llm.generate"
	// AgentTarget identifies the Agent selected by Core.
	AgentTarget = "@agent"
	// SchemaIn identifies the request JSON schema.
	SchemaIn = "github.com/AlonaBot/AlonaBot/sdk/llm.Request"
	// SchemaOut identifies the response JSON schema.
	SchemaOut = "github.com/AlonaBot/AlonaBot/sdk/llm.Response"
	// SchemaVersion is the version of the shared request and response schemas.
	SchemaVersion uint32 = 1
)

// Role identifies the speaker in a generation message.
type Role string

const (
	// RoleUser marks user input.
	RoleUser Role = "user"
	// RoleAssistant marks previous model output.
	RoleAssistant Role = "assistant"
)

// Message places media in slice order before Text. Role must be RoleUser or RoleAssistant.
type Message struct {
	Role  Role        `json:"role"`
	Text  string      `json:"text"`
	Media []MediaPart `json:"media,omitempty"`
}

// MediaPart accepts an uploaded ref.Token or an incoming segment's Source.Incoming.Token,
// together with its MIME, byte size and optional filename. Generate, Run and Transcribe grant read access.
type MediaPart struct {
	Token    string `json:"token,omitempty"` // Required for generation, runs and transcription; omitted from hook views by the Agent.
	MIME     string `json:"mime"`            // Required for modality selection.
	Size     uint64 `json:"size,omitempty"`
	Filename string `json:"filename,omitempty"`
}

// Modality classifies the MIME major type and treats other types as files.
//
//	modality := part.Modality()
//
// See [Generate text].
//
// [Generate text]: https://alonabot.github.io/en/docs/advanced/llm#generate-text
func (p MediaPart) Modality() string {
	major, _, ok := strings.Cut(p.MIME, "/")
	if ok {
		switch name := strings.ToLower(major); name {
		case "image", "video", "audio":
			return name
		}
	}
	return "file"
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

// Response holds generated text, the chosen model and any usage reported by the provider.
// InputTokens and OutputTokens are totals; ReasoningTokens is part of OutputTokens,
// and CacheReadTokens and CacheWriteTokens are part of InputTokens. A nil field means
// the provider omitted that value, while a reported zero is preserved.
type Response struct {
	Text             string `json:"text"`
	StopReason       string `json:"stop_reason,omitempty"`        // Provider stop reason, passed through unchanged.
	Model            string `json:"model"`                        // Name of the model configuration used.
	InputTokens      *int   `json:"input_tokens,omitempty"`       // Nil when the provider omits input usage.
	OutputTokens     *int   `json:"output_tokens,omitempty"`      // Nil when omitted. A reported zero is preserved.
	ReasoningTokens  *int   `json:"reasoning_tokens,omitempty"`   // Part of OutputTokens. Nil when omitted.
	CacheReadTokens  *int   `json:"cache_read_tokens,omitempty"`  // Part of InputTokens. Nil when omitted.
	CacheWriteTokens *int   `json:"cache_write_tokens,omitempty"` // Part of InputTokens. Nil when omitted.
}

// GenerateService binds the input and output types of the Agent text generation service.
var GenerateService = rpc.JSON[Request, Response](AgentTarget + "/" + ServiceName)

// Delta carries a text chunk with a sequence number starting at zero for each request.
type Delta struct {
	RequestID string `json:"request_id"`
	Sequence  uint64 `json:"sequence"`
	Text      string `json:"text"`
}

// GenerateStreamService binds the input, delta and result types of streaming text generation.
var GenerateStreamService = rpc.StreamJSON[Request, Delta, Response](AgentTarget + "/" + ServiceName + ".stream")

// Validate checks the message count, roles and output token limit.
//
//	err := llm.Validate(req)
//
// At least one message is required. Roles must be RoleUser or RoleAssistant and
// MaxOutputTokens must be nonnegative. Each attachment requires a token and MIME type.
// Any violation returns [errcode.InvalidArgument].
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
		for _, part := range msg.Media {
			if part.Token == "" {
				return errcode.InvalidArgument.New("media token must not be empty")
			}
			if part.MIME == "" {
				return errcode.InvalidArgument.New("media mime must not be empty")
			}
		}
	}
	return nil
}

// grantMedia replaces tokens on a private copy only when attachments are present.
func grantMedia(ctx context.Context, messages []Message) ([]Message, error) {
	var result []Message
	for i, msg := range messages {
		if len(msg.Media) == 0 {
			continue
		}
		if result == nil {
			result = slices.Clone(messages)
		}
		result[i].Media = slices.Clone(msg.Media)
		for j, part := range msg.Media {
			token, err := media.Grant(ctx, part.Token, AgentTarget)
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

// Generate returns a text response from the Agent.
//
// Ask for a single response using the default model.
//
//	response, err := llm.Generate(ctx, llm.Request{
//		Messages: []llm.Message{{Role: llm.RoleUser, Text: "Summarize this report:\n" + report}},
//	})
//	if err != nil {
//		return err
//	}
//	return c.Reply(response.Text)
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
//	return c.Reply(response.Text)
//
// The request must pass [Validate]. Pass a handler context to preserve its
// caller identity and deadline. A service error may accompany a partial
// response. See [Generate text].
//
// [Generate text]: https://alonabot.github.io/en/docs/advanced/llm#generate-text
func Generate(ctx context.Context, req Request) (Response, error) {
	if err := Validate(req); err != nil {
		return Response{}, err
	}
	var err error
	req.Messages, err = grantMedia(ctx, req.Messages)
	if err != nil {
		return Response{}, err
	}
	return GenerateService.Call(ctx, req)
}

// GenerateStream passes text chunks to onDelta in sequence and returns the final response.
//
//	response, err := llm.GenerateStream(ctx, req, func(delta llm.Delta) error {
//		_, err := io.WriteString(out, delta.Text)
//		return err
//	})
//
// The request must pass [Validate]. A nil onDelta returns [errcode.InvalidArgument].
// A callback error cancels the call. If the stream call fails, Text contains
// only the chunks accepted by onDelta. If the stream call succeeds but its
// final Text differs from those chunks, GenerateStream preserves the service
// response and returns [errcode.Internal].
func GenerateStream(ctx context.Context, req Request, onDelta func(Delta) error) (Response, error) {
	if err := Validate(req); err != nil {
		return Response{}, err
	}
	if onDelta == nil {
		return Response{}, errcode.InvalidArgument.New("stream callback is nil")
	}
	var err error
	req.Messages, err = grantMedia(ctx, req.Messages)
	if err != nil {
		return Response{}, err
	}
	var delivered strings.Builder
	response, err := GenerateStreamService.Call(ctx, req, func(delta Delta) error {
		if err := onDelta(delta); err != nil {
			return err
		}
		delivered.WriteString(delta.Text)
		return nil
	})
	if err != nil {
		response.Text = delivered.String()
		return response, err
	}
	if response.Text != delivered.String() {
		return response, errcode.Internal.New("stream response text differs from delivered deltas")
	}
	return response, nil
}
