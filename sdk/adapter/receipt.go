package adapter

import (
	"slices"
	"time"

	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// Receipt records the platform operations of one logical send in execution
// order. Use one recorder per send; mutation is not synchronized.
type Receipt struct {
	to    string
	parts []message.PartResult
}

// NewReceipt starts a receipt for the destination chat SID.
//
//	receipt := adapter.NewReceipt(to)
//
// to is copied into the final receipt. It is not parsed or authorized here.
func NewReceipt(to string) *Receipt {
	return &Receipt{to: to}
}

// Add records one platform operation and assigns its zero-based PartIndex.
//
//	receipt.Add(message.PartResult{Status: message.PartAccepted, SegmentIndexes: []uint32{0}, PlatformMessageIDs: []string{"42"}})
//
// Add sets PartIndex to the next operation number. SegmentIndexes still
// refer to positions in the original input chain. Add copies both input slices
// but keeps the original Error pointer.
func (r *Receipt) Add(part message.PartResult) {
	part.PartIndex = uint32(len(r.parts))
	part.SegmentIndexes = slices.Clone(part.SegmentIndexes)
	part.PlatformMessageIDs = slices.Clone(part.PlatformMessageIDs)
	r.parts = append(r.parts, part)
}

// MarkNotAttempted records one unattempted operation per group of segment indexes.
//
//	receipt.MarkNotAttempted([]uint32{1, 2}, []uint32{3})
func (r *Receipt) MarkNotAttempted(segmentGroups ...[]uint32) {
	for _, indexes := range segmentGroups {
		r.Add(message.PartResult{SegmentIndexes: indexes, Status: message.PartNotAttempted})
	}
}

// Result summarizes the send and returns the first error recorded by Add.
//
//	return receipt.Result(time.Now(), nil)
//
// The result lists every recorded operation. Repeated accepted message IDs
// appear once, in the order first seen. A successful operation can have no ID.
//
// The result shares its nested receipt slices and capabilitiesUsed. Pass
// the platform acceptance time as providerAcceptedAt, or the zero time if
// the platform did not report one.
//
// Keep the result even if Result also returns an error. An earlier operation
// may have succeeded.
func (r *Receipt) Result(providerAcceptedAt time.Time, capabilitiesUsed []message.Capability) (*message.SendResult, *errcode.Error) {
	// 1. Collect accepted message IDs and the first error in operation order.
	result := &message.SendResult{
		Session:            r.to,
		ProviderAcceptedAt: providerAcceptedAt, CapabilitiesUsed: capabilitiesUsed,
		PartResults: append([]message.PartResult(nil), r.parts...),
	}
	accepted, unknown := 0, false
	seen := make(map[string]bool)
	var safe *errcode.Error
	for _, part := range r.parts {
		if safe == nil && part.Error != nil {
			safe = part.Error
		}
		switch part.Status {
		case message.PartAccepted:
			accepted++
			for _, id := range part.PlatformMessageIDs {
				if !seen[id] {
					result.PlatformMessageIDs = append(result.PlatformMessageIDs, id)
					seen[id] = true
				}
			}
		case message.PartUnknown:
			unknown = true
		}
	}

	if len(result.PlatformMessageIDs) > 0 {
		result.PrimaryPlatformMessageID = result.PlatformMessageIDs[0]
	}

	// 2. Set the overall status from the operation receipts.
	// If no operation was accepted, distinguish an unknown result from a rejection.
	switch {
	case accepted > 0 && accepted == len(r.parts):
		result.Status = message.SendAccepted
	case accepted > 0:
		result.Status = message.SendPartial
	case unknown:
		result.Status = message.SendUnknown
	default:
		result.Status = message.SendRejected
	}

	return result, safe
}
