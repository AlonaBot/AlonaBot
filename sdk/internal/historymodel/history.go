// Package historymodel shares history values between the public SDK and wire converters.
package historymodel

import (
	"time"

	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// Record carries a message or an identity-only tombstone.
type Record struct {
	Session           string
	Key               int64
	PlatformMessageID string
	Time              time.Time
	SenderID          string
	DisplayName       string
	Chain             message.Chain
	Outgoing          bool
	Source            string
	Deleted           bool
}

// Cursor breaks timestamp ties with the local record key.
type Cursor struct {
	Time time.Time
	Key  int64
}

// Gap summarizes failed writes since startup or the last clear.
type Gap struct {
	First, Last time.Time
	Count       uint64
}

// Coverage reports proven bounds and known failures independently of pagination.
type Coverage struct {
	Since, Until time.Time
	Complete     bool
	Gap          Gap
}

// Page separates local continuation from the platform token.
type Page struct {
	Records   []Record
	Next      *Cursor
	NextToken string
	Coverage  Coverage
	Enabled   bool
	Supported bool
	Source    string
}

// PullRequest selects a platform page with optional half-open bounds.
type PullRequest struct {
	Session      string
	Since, Until time.Time
	Limit        uint32
	Token        string
}

// QueryRequest selects local records in ascending time and key order.
type QueryRequest struct {
	Session      string
	SenderID     string
	Keyword      string
	SegmentType  string
	Since, Until time.Time
	Limit        uint32
	After        *Cursor
}
