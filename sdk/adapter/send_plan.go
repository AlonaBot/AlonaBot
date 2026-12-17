package adapter

import (
	"context"
	"slices"

	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// SendPlanner describes the platform operations required for a logical send.
//
// If the instance implements SendPlanner, the SDK calls it before considering
// [ChainSender] or standalone send methods. The SDK does not try another sender
// when the plan fails.
//
// Use the supplied SID and message chain. Put segments that must be sent
// together in one operation, for example the images in an album. Wait until
// Execute runs to read media or send a request to the platform. An operation
// that never runs must not have sent anything.
//
// See [Send messages].
//
// [Send messages]: https://alonabot.github.io/en/docs/develop/adapter#send-messages-segment-chain-or-plan
type SendPlanner interface {
	// SendPlan returns the operations in platform execution order. On error,
	// the SDK discards the plan without executing any of its operations.
	SendPlan(ctx context.Context, to string, chain message.Chain) ([]SendOperation, *errcode.Error)
}

// SendOperation binds a physical operation to its original top-level segment indexes.
type SendOperation struct {
	// SegmentIndexes lists distinct zero-based positions in the full input chain.
	// Include the indexes of segments attached to a message, such as buttons.
	SegmentIndexes []uint32
	// Execute sends this operation using the supplied context. Preserve a
	// receipt alongside an error when the platform already accepted a part.
	Execute func(context.Context) (*message.SendResult, *errcode.Error)
}

// Accepted reports a completed operation, including when the platform returned no message ID.
//
//	return adapter.Accepted(messageID), nil
//
// Pass no IDs when the platform confirmed acceptance without returning IDs.
// Accepted copies ids; the caller may reuse the input slice.
func Accepted(ids ...string) *message.SendResult {
	return &message.SendResult{Status: message.SendAccepted, PlatformMessageIDs: slices.Clone(ids)}
}

// Rejected reports a platform refusal or an error before submission.
//
//	return adapter.Rejected(), safe
func Rejected() *message.SendResult {
	return &message.SendResult{Status: message.SendRejected}
}

// Unknown reports that the platform may have accepted an operation.
//
//	return adapter.Unknown(), safe
//
// Use it when a request may have reached the platform but no response
// confirms the outcome. Do not automatically resend such an operation.
func Unknown() *message.SendResult {
	return &message.SendResult{Status: message.SendUnknown}
}

// ExecuteSendPlan validates and runs a plan. This also supports direct sends outside the SDK runtime.
//
//	return adapter.ExecuteSendPlan(ctx, to, len(chain), operations)
//
// Pass the total number of top-level input segments as segments. The receipt
// uses to as the destination. Assign every input index to exactly one operation.
// One operation may report multiple receipts, such as uploads and the resulting
// message. An empty or invalid plan returns [errcode.InvalidArgument] without
// calling Execute.
//
// Operations run in the order supplied. If one is unsuccessful or returns an
// error, the SDK marks the remaining operations as not attempted. Cancellation
// between operations also stops the plan and returns [errcode.Cancelled] or
// [errcode.DeadlineExceeded]. Each callback must honor ctx while it runs.
//
// Keep the receipt even if the function also returns an error. An earlier
// operation may already have sent a message.
//
// See [Send messages].
//
// [Send messages]: https://alonabot.github.io/en/docs/develop/adapter#send-messages-segment-chain-or-plan
func ExecuteSendPlan(ctx context.Context, to string, segments int, operations []SendOperation) (*message.SendResult, *errcode.Error) {
	// 1. Check that each input segment has exactly one operation.
	// No callback runs if an index is missing, duplicated or out of range.
	if segments <= 0 || len(operations) == 0 {
		return nil, errcode.InvalidArgument.New("send plan requires at least one segment and operation")
	}
	missing := segments
	assigned := make([]bool, segments)
	for index, operation := range operations {
		if operation.Execute == nil || len(operation.SegmentIndexes) == 0 {
			return nil, errcode.InvalidArgument.Errorf("send operation %d requires a callback and input indexes", index)
		}
		for _, segment := range operation.SegmentIndexes {
			if uint64(segment) >= uint64(segments) || assigned[segment] {
				return nil, errcode.InvalidArgument.Errorf("send operation %d repeats or refers to invalid input index %d", index, segment)
			}
			assigned[segment] = true
			missing--
		}
	}
	if missing != 0 {
		return nil, errcode.InvalidArgument.New("send plan does not cover every input segment")
	}

	// 2. Run operations in order and keep the original segment indexes in the receipts.
	return executeSendPlan(ctx, to, operations)
}
