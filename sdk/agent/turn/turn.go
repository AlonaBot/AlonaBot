// Package turn starts and controls automatically delivered conversation turns.
package turn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/AlonaBot/AlonaBot/sdk/agent"
	"github.com/AlonaBot/AlonaBot/sdk/ai"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/media"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	"github.com/AlonaBot/AlonaBot/sdk/rpc"
)

// Request separates event content from temporary instructions and hook annotations.
type Request struct {
	Session     string            // Chat SID. Omit in a chat handler; required for scheduled work.
	Input       message.Chain     // Event content, without caller-supplied speaker authority.
	Instruction string            // One-turn direction, never attributed to a chat member.
	Metadata    map[string]string // Annotations for BeforeRun, outside the prompt.
}

// Handle holds only the stable run ID. Each call uses its own caller context.
type Handle struct{ id string }

// Reference identifies a retained turn in Agent service calls.
type Reference struct {
	RunID string `json:"run_id"`
}

// Submission carries native chain JSON after media delegation.
type Submission struct {
	Session     string            `json:"session,omitempty"`
	Input       json.RawMessage   `json:"input,omitempty"` // Decode as message.Chain; its custom codec precludes schema inference.
	Instruction string            `json:"instruction,omitempty"`
	Metadata    map[string]string `json:"metadata,omitempty"`
}

// Addition targets an existing turn with a native JSON message chain.
type Addition struct {
	RunID string          `json:"run_id"`
	Input json.RawMessage `json:"input"`
}

// Status reports the latest phase of a conversation turn.
type Status string

const (
	// Queued waits for the conversation slot.
	Queued Status = "queued"
	// Running processes model and tool requests.
	Running Status = "running"
	// Completed finished successfully.
	Completed Status = "completed"
	// Silent deliberately produced no reply.
	Silent Status = "silent"
	// Failed ended with an execution or delivery failure.
	Failed Status = "failed"
	// Cancelled stopped on request.
	Cancelled Status = "cancelled"
	// Interrupted ended unexpectedly.
	Interrupted Status = "interrupted"
)

// SteerReceipt reports whether the turn accepted the input.
type SteerReceipt string

const (
	// SteerAccepted queues input for the current turn.
	SteerAccepted SteerReceipt = "accepted"
	// SteerRejected leaves the next action to the caller.
	SteerRejected SteerReceipt = "rejected"
)

// Delivery records one delivery attempt in send order, grouped by platform message for streams.
type Delivery struct {
	Text     string         `json:"text"`               // Attempted text, retained even on failure.
	Messages []string       `json:"messages,omitempty"` // Platform-accepted message handles only.
	Accepted string         `json:"accepted"`           // Prefix of Text the platform last confirmed.
	Unknown  bool           `json:"unknown,omitempty"`  // The last request has an unknown outcome.
	Failure  *agent.Failure `json:"failure,omitempty"`
}

// Result keeps the candidate output separate from platform receipts.
type Result struct {
	Status     Status          `json:"status"`
	Run        agent.RunResult `json:"run"`   // Candidate text, steps and reported token totals.
	Model      string          `json:"model"` // Actual final model, empty if none ran.
	Deliveries []Delivery      `json:"deliveries,omitempty"`
	Failure    *agent.Failure  `json:"failure,omitempty"` // Retained execution error.
}

const (
	// OutputReady announces candidate text before delivery.
	OutputReady agent.EventName = "output_ready"
	// Sent reports a delivery attempt including partial failures.
	Sent agent.EventName = "sent"
	// Ended reports the terminal status.
	Ended agent.EventName = "ended"
)

// Event extends run deltas and tool events with delivery and terminal events.
type Event struct {
	agent.RunEvent
	Delivery *Delivery `json:"delivery,omitempty"`
	Status   Status    `json:"status,omitempty"`
}

var (
	// RunService accepts a new conversation turn.
	RunService = rpc.JSON[Submission, Reference]("@agent/agent.turn.run.v2")
	// GetService checks access to a retained turn.
	GetService = rpc.JSON[Reference, Reference]("@agent/agent.turn.get.v2")
	// StatusService reads the current phase.
	StatusService = rpc.JSON[Reference, Status]("@agent/agent.turn.status")
	// ResultService waits for the retained outcome.
	ResultService = rpc.JSON[Reference, Result]("@agent/agent.turn.result.v2")
	// EventsService streams live events and ends with the final status.
	EventsService = rpc.StreamJSON[Reference, Event, Status]("@agent/agent.turn.events.v2")
	// CancelService requests cancellation and acknowledges the resulting phase.
	CancelService = rpc.JSON[Reference, Status]("@agent/agent.turn.cancel")
	// FollowUpService queues a new turn in the original conversation.
	FollowUpService = rpc.JSON[Addition, Reference]("@agent/agent.turn.follow_up.v2")
	// SteerService offers input to the current turn.
	SteerService = rpc.JSON[Addition, SteerReceipt]("@agent/agent.turn.steer.v2")
)

// Run queues an automatically delivered conversation turn.
//
//	handle, err := turn.Run(ctx, turn.Request{Instruction: "Summarize the discussion."})
//
// Pass a chat context or set Session explicitly. Media and service errors
// propagate to the caller. See [Agent].
//
// [Agent]: https://alonabot.github.io/en/docs/advanced/llm
func Run(ctx context.Context, request Request) (Handle, error) {
	if request.Session == "" {
		if chat, ok := ctx.(interface{ Session() string }); ok {
			request.Session = chat.Session()
		}
	}
	input, err := encodeTurnInput(ctx, request.Input)
	if err != nil {
		return Handle{}, err
	}
	return turnHandle(RunService.Call(ctx, Submission{Session: request.Session, Input: input, Instruction: request.Instruction, Metadata: request.Metadata}))
}

// turnHandle preserves an acknowledged ID alongside a service error.
func turnHandle(ref Reference, err error) (Handle, error) {
	if err == nil && ref.RunID == "" {
		return Handle{}, errcode.Internal.New("agent returned an empty turn id")
	}
	return Handle{id: ref.RunID}, err
}

// Get reconnects the original plugin to a retained turn after reload.
//
//	handle, err := turn.Get(ctx, id)
//
// Pass a fresh ctx and the saved ID. PermissionDenied, NotFound and Unavailable
// distinguish denied access, missing turns and service interruption. See [Agent].
//
// [Agent]: https://alonabot.github.io/en/docs/advanced/llm
func Get(ctx context.Context, id string) (Handle, error) {
	return turnHandle(GetService.Call(ctx, Reference{id}))
}

// ID returns the stable run ID locally without a service call.
//
//	id := handle.ID()
//
// The zero handle returns an empty string. See [Agent].
//
// [Agent]: https://alonabot.github.io/en/docs/advanced/llm
func (t Handle) ID() string { return t.id }

// Status queries the latest phase.
//
//	status, err := handle.Status(ctx)
//
// ctx bounds the query. Service errors are preserved. See [Agent].
//
// [Agent]: https://alonabot.github.io/en/docs/advanced/llm
func (t Handle) Status(ctx context.Context) (Status, error) {
	return StatusService.Call(ctx, Reference{t.id})
}

// Result waits for the outcome, including any partial delivery.
// The retention period starts when the turn ends. Repeated reads during this period return the same outcome.
//
//	result, err := handle.Result(ctx)
//
// Cancelling ctx stops only the wait. Errors may accompany a result. See [Agent].
//
// [Agent]: https://alonabot.github.io/en/docs/advanced/llm
func (t Handle) Result(ctx context.Context) (Result, error) {
	return ResultService.Call(ctx, Reference{t.id})
}

// Events subscribes to live events without replay and returns the final status.
//
//	status, err := handle.Events(ctx, func(e turn.Event) error { if e.Part!=nil {fmt.Print(e.Part.Text)}; return nil })
//
// Cancelling ctx or returning an error stops only the subscription. A nil
// callback returns InvalidArgument. See [Agent].
//
// [Agent]: https://alonabot.github.io/en/docs/advanced/llm
func (t Handle) Events(ctx context.Context, onEvent func(Event) error) (Status, error) {
	return EventsService.Call(ctx, Reference{t.id}, onEvent)
}

// Cancel requests that the Agent stop further work and returns the acknowledged status.
//
//	status, err := handle.Cancel(ctx)
//
// ctx bounds the request. Check Result for partial work after cancellation. See [Agent].
//
// [Agent]: https://alonabot.github.io/en/docs/advanced/llm
func (t Handle) Cancel(ctx context.Context) (Status, error) {
	return CancelService.Call(ctx, Reference{t.id})
}

// FollowUp queues input after this turn and returns a new handle.
//
//	next, err := handle.FollowUp(ctx, input)
//
// ctx covers media grants and submission. Propagate errors and return from
// tools before waiting on the same conversation. See [Agent].
//
// [Agent]: https://alonabot.github.io/en/docs/advanced/llm
func (t Handle) FollowUp(ctx context.Context, input message.Chain) (Handle, error) {
	raw, err := encodeTurnInput(ctx, input)
	if err != nil {
		return Handle{}, err
	}
	return turnHandle(FollowUpService.Call(ctx, Addition{t.id, raw}))
}

// Steer offers input to this turn without scheduling another.
//
//	receipt, err := handle.Steer(ctx, input)
//
// ctx covers grants and submission. Rejection is a receipt; grant and
// service failures return errors. See [Agent].
//
// [Agent]: https://alonabot.github.io/en/docs/advanced/llm
func (t Handle) Steer(ctx context.Context, input message.Chain) (SteerReceipt, error) {
	raw, err := encodeTurnInput(ctx, input)
	if err != nil {
		return "", err
	}
	return SteerService.Call(ctx, Addition{t.id, raw})
}

// encodeTurnInput validates the chain before granting media access on a copy.
func encodeTurnInput(ctx context.Context, input message.Chain) (json.RawMessage, error) {
	if input == nil {
		return nil, nil
	}

	// 1. Reject unencodable input before issuing any media grants.
	if _, err := json.Marshal(input); err != nil {
		return nil, errors.Join(errcode.InvalidArgument.New("encode turn input"), err)
	}

	// 2. Encode the copy with the delegated media tokens.
	chain, err := grantChain(ctx, input)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(chain)
	if err != nil {
		return nil, errors.Join(errcode.InvalidArgument.New("encode turn input"), err)
	}
	return raw, nil
}

// grantChain copies nested forwards and quote snapshots to protect caller tokens.
func grantChain(ctx context.Context, input message.Chain) (message.Chain, error) {
	chain := slices.Clone(input)
	for i, segment := range chain {
		var err error
		switch part := segment.(type) {
		case message.ImageSegment:
			err = grantSource(ctx, &part.Source)
			chain[i] = part
		case message.VideoSegment:
			err = grantSource(ctx, &part.Source)
			chain[i] = part
		case message.VoiceSegment:
			err = grantSource(ctx, &part.Source)
			chain[i] = part
		case message.FileSegment:
			err = grantSource(ctx, &part.Source)
			chain[i] = part
		case message.ForwardSegment:
			part.Items = slices.Clone(part.Items)
			for j := range part.Items {
				part.Items[j].Chain, err = grantChain(ctx, part.Items[j].Chain)
				if err != nil {
					return nil, fmt.Errorf("grant segment %d forward %d: %w", i, j, err)
				}
			}
			chain[i] = part
		case message.ReferenceSegment:
			if part.Snapshot != nil {
				snapshot := *part.Snapshot
				snapshot.Chain, err = grantChain(ctx, snapshot.Chain)
				part.Snapshot = &snapshot
				chain[i] = part
			}
		}
		if err != nil {
			return nil, fmt.Errorf("grant turn segment %d: %w", i, err)
		}
	}
	return chain, nil
}

// grantSource replaces a managed media token on the private source copy.
func grantSource(ctx context.Context, src *message.MediaSource) error {
	if src.Incoming != nil {
		incoming := *src.Incoming
		src.Incoming = &incoming
		token, err := media.Grant(ctx, incoming.Token, ai.AgentTarget)
		incoming.Token = token
		return err
	}
	if src.MediaRef != "" {
		token, err := media.Grant(ctx, src.MediaRef, ai.AgentTarget)
		src.MediaRef = token
		return err
	}
	return nil
}
