package message

import "github.com/AlonaBot/AlonaBot/sdk/errcode"

// DeleteItemResult reports the status and any safe error for one input message ID.
type DeleteItemResult struct {
	PlatformMessageID string
	Status            PartStatus
	Error             *errcode.Error
}

// DeleteResult contains one result per input message reference in order, including duplicate IDs.
type DeleteResult struct {
	Session string
	Items   []DeleteItemResult
}
