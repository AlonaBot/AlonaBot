package adapter

import (
	"context"
	"slices"

	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// SendPlanner describes the platform operations required for a logical send.
//
// A plan takes precedence over [ChainSender] and standalone senders. Plan using
// the authorized SID and normalized chain. Group segments that the platform
// must send together, such as an album. Defer media reads and platform writes
// to each operation's Execute callback so unattempted operations have no
// effects. The SDK does not fall back to another sender after a plan fails.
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
// segments is the count of top-level segments in the chain; to identifies
// the destination in the receipt. Each input index must belong to exactly
// one operation. A single operation can return several physical receipts,
// such as uploads followed by a message. An empty or invalid plan returns
// [errcode.InvalidArgument] without executing callbacks.
//
// Operations run in slice order. The first unsuccessful operation, error,
// or cancellation stops execution; later operations are marked not attempted.
// Preserve a non-nil receipt even when an error accompanies it. When ctx
// ends between operations, the error is [errcode.Cancelled] or
// [errcode.DeadlineExceeded]. Callbacks must honor ctx during their own work.
//
// See [Send messages].
//
// [Send messages]: https://alonabot.github.io/en/docs/develop/adapter#send-messages-segment-chain-or-plan
func ExecuteSendPlan(ctx context.Context, to string, segments int, operations []SendOperation) (*message.SendResult, *errcode.Error) {
	// 1. Require complete, disjoint coverage before allowing a platform operation.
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

	// 2. Run the validated plan without reassigning source indexes.
	return executeSendPlan(ctx, to, operations)
}
