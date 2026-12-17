package adapter

import (
	"context"
	"slices"

	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// SendPlanner optionally plans the physical operations of a logical send.
//
// A plan takes precedence over [ChainSender] and standalone senders. Plan using
// the authorized SID and normalized chain; defer reads and platform mutations
// to each operation's Execute callback. The SDK never falls back after a plan
// fails. See https://alonabot.github.io/en/docs/develop/adapter.
type SendPlanner interface {
	SendPlan(ctx context.Context, to string, chain message.Chain) ([]SendOperation, *errcode.Error)
}

// SendOperation binds a physical operation to its original top-level segment indexes.
type SendOperation struct {
	SegmentIndexes []uint32
	Execute        func(context.Context) (*message.SendResult, *errcode.Error)
}

// Accepted reports a completed operation, including when the platform returned no message ID.
//
//	return adapter.Accepted(messageID), nil
func Accepted(ids ...string) *message.SendResult {
	return &message.SendResult{Status: message.SendAccepted, PlatformMessageIDs: slices.Clone(ids)}
}

// Rejected reports a platform refusal or an error before submission.
//
//	return adapter.Rejected(), safe
func Rejected() *message.SendResult {
	return &message.SendResult{Status: message.SendRejected}
}

// Unknown reports an operation whose platform outcome is unknown. Do not resend it automatically.
//
//	return adapter.Unknown(), safe
func Unknown() *message.SendResult {
	return &message.SendResult{Status: message.SendUnknown}
}

// ExecuteSendPlan validates and runs a plan. This also supports direct sends outside the SDK runtime.
//
//	return adapter.ExecuteSendPlan(ctx, to, len(chain), operations)
//
// Each input segment must belong to exactly one planned operation. A single
// operation can return multiple physical receipts, such as uploads followed
// by a message. On error or cancellation, later operations are not attempted.
// See https://alonabot.github.io/en/docs/develop/adapter.
func ExecuteSendPlan(ctx context.Context, to string, segments int, operations []SendOperation) (*message.SendResult, *errcode.Error) {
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
	return executeSendPlan(ctx, to, operations)
}
