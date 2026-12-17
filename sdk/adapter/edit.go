package adapter

import "github.com/AlonaBot/AlonaBot/sdk/internal/adapterhost"

// Editor optionally changes a platform message within an authorized SID.
// Preserve the platform receipt when an error accompanies an accepted part.
// If the instance does not implement Editor, the SDK returns Unsupported
// when Core requests an edit.
type Editor = adapterhost.Editor
