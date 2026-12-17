package adapter

import "github.com/AlonaBot/AlonaBot/sdk/internal/adapterhost"

// Deleter optionally retracts platform message IDs within an authorized SID.
// Keep one result per input ID in order. After a rejection or unknown
// outcome, mark later entries as not attempted so callers can distinguish
// them from requests whose effects are uncertain.
type Deleter = adapterhost.Deleter
