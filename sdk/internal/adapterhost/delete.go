package adapterhost

import (
	"context"

	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// Deleter optionally retracts messages on an adapter instance.
// Return one result per input ID in order. After a rejection or unknown outcome, mark later entries as [message.PartNotAttempted].
type Deleter interface {
	Delete(ctx context.Context, to string, platformMessageIDs []string) (*message.DeleteResult, *errcode.Error)
}
