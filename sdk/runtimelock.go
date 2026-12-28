package sdk

import (
	"errors"
	"fmt"
	"path/filepath"

	"github.com/AlonaBot/AlonaBot/internal/shared/oslock"
)

// acquireRuntimeLock locks the component's runtime before opening its database or invoking user code.
// A lock held by a previous runtime or Core's shutdown copy makes startup fail immediately.
// Keep the lock file in place so every caller uses the same file for exclusion.
func acquireRuntimeLock(path string) (*oslock.Lock, error) {
	switch {
	case path == "":
		return nil, errors.New("missing runtime lock path (the plugin must be started by Core)")
	case !filepath.IsAbs(path):
		return nil, fmt.Errorf("runtime lock path must be absolute, got %q", path)
	}
	l, err := oslock.TryLock(path)
	if errors.Is(err, oslock.ErrLocked) {
		return nil, fmt.Errorf("another instance or Core still holds runtime.lock, refusing to start: %w", err)
	}
	return l, err
}
