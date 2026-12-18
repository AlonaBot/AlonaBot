package message

import (
	"time"

	"github.com/AlonaBot/AlonaBot/sdk/errcode"
)

// SendStatus describes the overall outcome of one logical send.
type SendStatus int

const (
	SendAccepted SendStatus = iota + 1 // SendAccepted indicates every operation was accepted.
	SendPartial                        // SendPartial indicates some operations were accepted.
	SendRejected                       // SendRejected indicates the send was rejected.
	SendUnknown                        // SendUnknown indicates that the platform outcome is unknown.
)

// PartStatus describes the outcome of one platform operation.
type PartStatus int

const (
	PartAccepted     PartStatus = iota + 1 // PartAccepted indicates the operation was accepted.
	PartRejected                           // PartRejected indicates the operation was rejected.
	PartUnknown                            // PartUnknown indicates the outcome is unknown.
	PartNotAttempted                       // PartNotAttempted indicates an earlier failure prevented the operation.
)

// PartResult links a platform operation to its input segment indexes and carries its full receipt.
type PartResult struct {
	PartIndex             uint32
	SegmentIndexes        []uint32
	Status                PartStatus
	PlatformMessageIDs    []string
	MessageIDsUnavailable bool
	Error                 *errcode.Error
}

// SendResult contains the confirmed messages and operation receipts for one logical send.
type SendResult struct {
	Status                   SendStatus
	Session                  string
	PlatformMessageIDs       []string // Unique confirmed IDs in first-seen operation order. Markup updates remain in PartResults.
	PrimaryPlatformMessageID string
	ProviderAcceptedAt       time.Time
	CapabilitiesUsed         []Capability
	PartResults              []PartResult
}

// StreamMessage describes one platform message produced by Stream.
type StreamMessage struct {
	Ref      string        // Reference from the first send; empty when it failed.
	Text     string        // All text generated for this message.
	Accepted string        // Prefix of Text the platform last confirmed.
	Unknown  bool          // The last request has an unknown outcome.
	Results  []*SendResult // Send and edit receipts for this message, in request order.
}

// Ref returns the primary message reference, or an empty string if it is unavailable.
//
//	ref := result.Ref()
func (r *SendResult) Ref() string {
	if r.PrimaryPlatformMessageID == "" || r.Session == "" {
		return ""
	}
	return Ref(r.Session, r.PrimaryPlatformMessageID)
}

// Refs returns the confirmed message references in platform receipt order.
//
//	refs := result.Refs()
func (r *SendResult) Refs() []string {
	var refs []string
	for _, id := range r.PlatformMessageIDs {
		refs = append(refs, Ref(r.Session, id))
	}
	return refs
}
