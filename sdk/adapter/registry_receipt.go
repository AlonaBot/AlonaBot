package adapter

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// sendSegments sends standalone segments in order and preserves partial receipts. It marks later segments unattempted after cancellation, an error or an incomplete send.
func sendSegments[I Instance](instance I, ctx context.Context, to string, operations []sendSegment[I]) (*message.SendResult, *errcode.Error) {
	plan := make([]SendOperation, len(operations))
	for index, send := range operations {
		plan[index] = SendOperation{SegmentIndexes: []uint32{uint32(index)}, Execute: func(ctx context.Context) (*message.SendResult, *errcode.Error) {
			return send(instance, ctx, to)
		}}
	}
	return executeSendPlan(ctx, to, plan)
}

// executeSendPlan runs a validated plan in order, records all attempted
// operations, and returns the stopping error with the aggregate receipt.
// Callers must supply non-nil callbacks whose indexes cover the input chain.
func executeSendPlan(ctx context.Context, to string, operations []SendOperation) (*message.SendResult, *errcode.Error) {
	receipt := NewReceipt(to)
	var acceptedAt time.Time
	var capabilities []message.Capability
	var firstError *errcode.Error
	var confirmedPartialIDs []string
	primary := ""
	for index, operation := range operations {
		// 1. Check cancellation before attempting the next operation.
		if safe := sendContextError(ctx); safe != nil {
			firstError = safe
			for next := index; next < len(operations); next++ {
				receipt.MarkNotAttempted(operations[next].SegmentIndexes)
			}
			break
		}

		// 2. Execute one operation and collect its send-level metadata. Some
		// platforms confirm message IDs without itemizing the partial result.
		result, safe := operation.Execute(ctx)
		parts := segmentParts(result)
		if result != nil {
			// A partial result without operation details still confirms these IDs at the send level.
			if result.Status == message.SendPartial && len(result.PartResults) == 0 {
				confirmedPartialIDs = slices.Clone(result.PlatformMessageIDs)
				if len(confirmedPartialIDs) == 0 && result.PrimaryPlatformMessageID != "" {
					confirmedPartialIDs = []string{result.PrimaryPlatformMessageID}
				}
			}
			if primary == "" && (result.Status == message.SendAccepted || result.Status == message.SendPartial) {
				primary = result.PrimaryPlatformMessageID
				if primary == "" && len(result.PlatformMessageIDs) > 0 {
					primary = result.PlatformMessageIDs[0]
				}
			}
			if result.ProviderAcceptedAt.After(acceptedAt) {
				acceptedAt = result.ProviderAcceptedAt
			}
			for _, capability := range result.CapabilitiesUsed {
				if !slices.ContainsFunc(capabilities, func(existing message.Capability) bool {
					return existing.Name == capability.Name && existing.Version == capability.Version
				}) {
					capabilities = append(capabilities, capability)
				}
			}
		}

		// 3. Attach each result to the operation's original input positions.
		// Preserve part-specific errors instead of overwriting them with a
		// broader error returned by the callback.
		if safe != nil && !slices.ContainsFunc(parts, func(part message.PartResult) bool { return part.Error != nil }) {
			for i := range parts {
				if parts[i].Status == message.PartRejected || parts[i].Status == message.PartUnknown {
					parts[i].Error = safe
					break
				}
			}
		}
		if safe == nil {
			for _, part := range parts {
				if part.Error != nil {
					safe = part.Error
					break
				}
			}
		}
		accepted := result != nil && result.Status == message.SendAccepted
		for _, part := range parts {
			accepted = accepted && part.Status == message.PartAccepted
			part.SegmentIndexes = operation.SegmentIndexes
			receipt.Add(part)
		}
		if safe == nil && accepted {
			continue
		}

		// 4. Keep the stopping error and record the remaining operations as
		// unattempted, without running their callbacks.
		firstError = safe
		for next := index + 1; next < len(operations); next++ {
			receipt.MarkNotAttempted(operations[next].SegmentIndexes)
		}
		break
	}

	// Merge IDs confirmed only at the send level without treating their
	// individual operations as accepted.
	result, safe := receipt.Result(acceptedAt, capabilities)
	for _, id := range confirmedPartialIDs {
		if !slices.Contains(result.PlatformMessageIDs, id) {
			result.PlatformMessageIDs = append(result.PlatformMessageIDs, id)
		}
	}
	if len(confirmedPartialIDs) > 0 {
		result.Status = message.SendPartial
	}
	if primary != "" {
		result.PrimaryPlatformMessageID = primary
	}
	if firstError != nil {
		safe = firstError
	}
	return result, safe
}

// segmentParts returns a shallow copy of detailed receipts, or describes
// a result without details as one operation. A nil result is rejected. A
// partial result has an unknown operation status but may confirm message IDs;
// an accepted result without IDs remains accepted.
func segmentParts(result *message.SendResult) []message.PartResult {
	if result == nil {
		return []message.PartResult{{Status: message.PartRejected}}
	}
	if len(result.PartResults) > 0 {
		return slices.Clone(result.PartResults)
	}
	part := message.PartResult{Status: message.PartRejected, PlatformMessageIDs: result.PlatformMessageIDs}
	if len(part.PlatformMessageIDs) == 0 && result.PrimaryPlatformMessageID != "" {
		part.PlatformMessageIDs = []string{result.PrimaryPlatformMessageID}
	}
	switch result.Status {
	case message.SendAccepted:
		part.Status = message.PartAccepted
		part.MessageIDsUnavailable = len(part.PlatformMessageIDs) == 0
	case message.SendUnknown, message.SendPartial:
		part.Status = message.PartUnknown
	}
	return []message.PartResult{part}
}

// sendContextError returns the public deadline or cancellation error, or nil while ctx is active.
func sendContextError(ctx context.Context) *errcode.Error {
	if err := ctx.Err(); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return errcode.DeadlineExceeded.New(err.Error())
		}
		return errcode.Cancelled.New(err.Error())
	}
	return nil
}
