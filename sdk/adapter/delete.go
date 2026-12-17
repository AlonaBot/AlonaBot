package adapter

import "github.com/AlonaBot/AlonaBot/sdk/internal/adapterhost"

// Deleter optionally retracts messages on an adapter instance.
// Return one result per input ID in order. After a rejection or unknown outcome, mark later entries as [message.PartNotAttempted].
type Deleter = adapterhost.Deleter
