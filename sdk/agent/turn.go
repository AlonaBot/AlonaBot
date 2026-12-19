package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	"github.com/AlonaBot/AlonaBot/sdk/rpc"
)

// TurnRequest separates event content from temporary instructions and hook annotations.
type TurnRequest struct {
	Session     string            // Chat SID. Omit in a chat handler; required for scheduled work.
	Input       message.Chain     // Event content, without caller-supplied speaker authority.
	Instruction string            // One-turn direction, never attributed to a chat member.
	Metadata    map[string]string // Annotations for BeforeRun, outside the prompt.
}

// Turn holds only the stable run ID. Each call uses its own caller context.
type Turn struct{ id string }

// TurnReference identifies a retained turn in Agent service calls.
type TurnReference struct {
	RunID string `json:"run_id"`
}

// TurnSubmission carries native chain JSON after media delegation.
type TurnSubmission struct {
	Session     string            `json:"session,omitempty"`
	Input       json.RawMessage   `json:"input,omitempty"` // Decode as message.Chain; its custom codec precludes schema inference.
	Instruction string            `json:"instruction,omitempty"`
	Metadata    map[string]string `json:"metadata,omitempty"`
}

// TurnAddition targets an existing turn with a native JSON message chain.
type TurnAddition struct {
	RunID string          `json:"run_id"`
	Input json.RawMessage `json:"input"`
}

// TurnStatus reports the latest phase of a conversation turn.
type TurnStatus string

const (
	// TurnQueued waits for the conversation slot.
	TurnQueued TurnStatus = "queued"
	// TurnRunning processes model and tool requests.
	TurnRunning TurnStatus = "running"
	// TurnPendingDelivery awaits automatic delivery.
	TurnPendingDelivery TurnStatus = "pending_delivery"
	// TurnCompleted finished successfully.
	TurnCompleted TurnStatus = "completed"
	// TurnSilent deliberately produced no reply.
	TurnSilent TurnStatus = "silent"
	// TurnFailed ended with an execution or delivery failure.
	TurnFailed TurnStatus = "failed"
	// TurnCancelled stopped on request.
	TurnCancelled TurnStatus = "cancelled"
	// TurnInterrupted ended unexpectedly.
	TurnInterrupted TurnStatus = "interrupted"
)

// SteerReceipt distinguishes admission from actual consumption of input.
type SteerReceipt string

const (
	// SteerAccepted queues input for the current turn.
	SteerAccepted SteerReceipt = "accepted"
	// SteerConsumed confirms the turn used the input.
	SteerConsumed SteerReceipt = "consumed"
	// SteerRejected leaves the next action to the caller.
	SteerRejected SteerReceipt = "rejected"
)

// TurnDelivery records one delivery attempt in send order, grouped by platform message for streams.
type TurnDelivery struct {
	Text     string   `json:"text"`               // Attempted text, retained even on failure.
	Messages []string `json:"messages,omitempty"` // Platform-accepted message handles only.
	Accepted string   `json:"accepted"`           // Prefix of Text the platform last confirmed.
	Unknown  bool     `json:"unknown,omitempty"`  // The last request has an unknown outcome.
	Failure  *Failure `json:"failure,omitempty"`
}

// TurnResult keeps the candidate output separate from platform receipts.
type TurnResult struct {
	Status     TurnStatus     `json:"status"`
	Run        RunResult      `json:"run"`   // Candidate text, steps and reported token totals.
	Model      string         `json:"model"` // Actual final model, empty if none ran.
	Deliveries []TurnDelivery `json:"deliveries,omitempty"`
	Failure    *Failure       `json:"failure,omitempty"` // Retained execution error.
}

const (
	// TurnOutputReady announces candidate text before delivery.
	TurnOutputReady EventKind = "output_ready"
	// TurnSent reports a delivery attempt including partial failures.
	TurnSent EventKind = "sent"
	// TurnEnded reports the terminal status.
	TurnEnded EventKind = "ended"
)

// TurnEvent extends run deltas and tool events with delivery and terminal events.
type TurnEvent struct {
	RunEvent
	Delivery *TurnDelivery `json:"delivery,omitempty"`
	Status   TurnStatus    `json:"status,omitempty"`
}

var (
	// RunTurnService accepts a new conversation turn.
	RunTurnService = rpc.JSON[TurnSubmission, TurnReference]("@agent/agent.turn.run")
	// GetTurnService checks access to a retained turn.
	GetTurnService = rpc.JSON[TurnReference, TurnReference]("@agent/agent.turn.get")
	// TurnStatusService reads the current phase.
	TurnStatusService = rpc.JSON[TurnReference, TurnStatus]("@agent/agent.turn.status")
	// TurnResultService waits for the retained outcome.
	TurnResultService = rpc.JSON[TurnReference, TurnResult]("@agent/agent.turn.result")
	// TurnEventsService streams live events and ends with the final status.
	TurnEventsService = rpc.StreamJSON[TurnReference, TurnEvent, TurnStatus]("@agent/agent.turn.events")
	// TurnCancelService requests cancellation and acknowledges the resulting phase.
	TurnCancelService = rpc.JSON[TurnReference, TurnStatus]("@agent/agent.turn.cancel")
	// TurnFollowUpService queues a new turn in the original conversation.
	TurnFollowUpService = rpc.JSON[TurnAddition, TurnReference]("@agent/agent.turn.follow_up")
	// TurnSteerService offers input to the current turn.
	TurnSteerService = rpc.JSON[TurnAddition, SteerReceipt]("@agent/agent.turn.steer")
)

// RunTurn queues an automatically delivered conversation turn.
//
//	turn, err := agent.RunTurn(ctx, agent.TurnRequest{Instruction: "Summarize the discussion."})
//
// Pass a chat context or set Session explicitly. Media and service errors
// propagate to the caller. See [Agent].
//
// [Agent]: https://alonabot.github.io/en/docs/advanced/llm
func RunTurn(ctx context.Context, request TurnRequest) (Turn, error) {
	if request.Session == "" {
		if chat, ok := ctx.(interface{ Session() string }); ok {
			request.Session = chat.Session()
		}
	}
	input, err := encodeTurnInput(ctx, request.Input)
	if err != nil {
		return Turn{}, err
	}
	return turnHandle(RunTurnService.Call(ctx, TurnSubmission{Session: request.Session, Input: input, Instruction: request.Instruction, Metadata: request.Metadata}))
}

// turnHandle preserves an acknowledged ID alongside a service error.
func turnHandle(ref TurnReference, err error) (Turn, error) {
	if err == nil && ref.RunID == "" {
		return Turn{}, errcode.Internal.New("agent returned an empty turn id")
	}
	return Turn{id: ref.RunID}, err
}

// GetTurn reconnects the original plugin to a retained turn after reload.
//
//	turn, err := agent.GetTurn(ctx, id)
//
// Pass a fresh ctx and the saved ID. PermissionDenied, NotFound and Unavailable
// distinguish denied access, missing turns and service interruption. See [Agent].
//
// [Agent]: https://alonabot.github.io/en/docs/advanced/llm
func GetTurn(ctx context.Context, id string) (Turn, error) {
	return turnHandle(GetTurnService.Call(ctx, TurnReference{id}))
}

// ID returns the stable run ID locally without a service call.
//
//	id := turn.ID()
//
// The zero handle returns an empty string. See [Agent].
//
// [Agent]: https://alonabot.github.io/en/docs/advanced/llm
func (t Turn) ID() string { return t.id }

// Status queries the latest phase.
//
//	status, err := turn.Status(ctx)
//
// ctx bounds the query. Service errors are preserved. See [Agent].
//
// [Agent]: https://alonabot.github.io/en/docs/advanced/llm
func (t Turn) Status(ctx context.Context) (TurnStatus, error) {
	return TurnStatusService.Call(ctx, TurnReference{t.id})
}

// Result waits for the outcome, including any partial delivery.
//
//	result, err := turn.Result(ctx)
//
// Cancelling ctx stops only the wait. Errors may accompany a result. See [Agent].
//
// [Agent]: https://alonabot.github.io/en/docs/advanced/llm
func (t Turn) Result(ctx context.Context) (TurnResult, error) {
	return TurnResultService.Call(ctx, TurnReference{t.id})
}

// Events subscribes to live events without replay.
//
//	err := turn.Events(ctx, func(e agent.TurnEvent) error { fmt.Print(e.Text); return nil })
//
// Cancelling ctx or returning an error stops only the subscription. A nil
// callback returns InvalidArgument. See [Agent].
//
// [Agent]: https://alonabot.github.io/en/docs/advanced/llm
func (t Turn) Events(ctx context.Context, onEvent func(TurnEvent) error) error {
	_, err := TurnEventsService.Call(ctx, TurnReference{t.id}, onEvent)
	return err
}

// Cancel requests that the Agent stop further work, retaining prior effects.
//
//	err := turn.Cancel(ctx)
//
// ctx bounds the request. Check Result for partial work after cancellation. See [Agent].
//
// [Agent]: https://alonabot.github.io/en/docs/advanced/llm
func (t Turn) Cancel(ctx context.Context) error {
	_, err := TurnCancelService.Call(ctx, TurnReference{t.id})
	return err
}

// FollowUp queues input after this turn and returns a new handle.
//
//	next, err := turn.FollowUp(ctx, input)
//
// ctx covers media grants and submission. Propagate errors and return from
// tools before waiting on the same conversation. See [Agent].
//
// [Agent]: https://alonabot.github.io/en/docs/advanced/llm
func (t Turn) FollowUp(ctx context.Context, input message.Chain) (Turn, error) {
	raw, err := encodeTurnInput(ctx, input)
	if err != nil {
		return Turn{}, err
	}
	return turnHandle(TurnFollowUpService.Call(ctx, TurnAddition{t.id, raw}))
}

// Steer offers input to this turn without scheduling another.
//
//	receipt, err := turn.Steer(ctx, input)
//
// ctx covers grants and submission. Rejection is a receipt; grant and
// service failures return errors. See [Agent].
//
// [Agent]: https://alonabot.github.io/en/docs/advanced/llm
func (t Turn) Steer(ctx context.Context, input message.Chain) (SteerReceipt, error) {
	raw, err := encodeTurnInput(ctx, input)
	if err != nil {
		return "", err
	}
	return TurnSteerService.Call(ctx, TurnAddition{t.id, raw})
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
		token, err := grantToken(ctx, incoming.Token)
		incoming.Token = token
		return err
	}
	if src.MediaRef != "" {
		token, err := grantToken(ctx, src.MediaRef)
		src.MediaRef = token
		return err
	}
	return nil
}
