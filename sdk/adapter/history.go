package adapter

import "github.com/AlonaBot/AlonaBot/sdk/internal/adapterhost"

// HistoryReader declares optional per-instance platform history access.
// Return false for unsupported chat types. Preserve partial pages alongside errors.
type HistoryReader = adapterhost.HistoryReader
