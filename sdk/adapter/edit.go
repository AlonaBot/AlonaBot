package adapter

import "github.com/AlonaBot/AlonaBot/sdk/internal/adapterhost"

// Editor optionally edits a message on an adapter instance. Preserve the platform receipt even when an error accompanies it.
// An instance without Editor returns [errcode.Unsupported] when Core requests an edit.
type Editor = adapterhost.Editor
