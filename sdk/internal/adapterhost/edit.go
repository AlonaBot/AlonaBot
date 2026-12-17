package adapterhost

import (
	"context"

	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// Editor optionally edits a message on an adapter instance. Preserve the platform receipt even when an error accompanies it.
// An instance without Editor returns [errcode.Unsupported] when Core requests an edit.
type Editor interface {
	Edit(ctx context.Context, to string, platformMessageID string, chain message.Chain) (*message.SendResult, *errcode.Error)
}
