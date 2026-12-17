package adapterhost

import (
	"context"
	"github.com/AlonaBot/AlonaBot/sdk/history"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// HistoryReader declares optional per-instance platform history access.
// Return false for unsupported chat types. Preserve partial pages alongside errors.
type HistoryReader interface {
	SupportsHistory(chatType message.ChatType) bool
	PullHistory(context.Context, history.PullRequest) (*history.Page, error)
}
