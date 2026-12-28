package config

// Change holds independent read-only snapshots for a hot update. The SDK publishes New after the callback succeeds.
type Change struct {
	PreviousRevision uint64
	Revision         uint64
	Old              Config
	New              Config
	ChangedPaths     []string
}

// SyncError reports a committed update whose configuration file failed to sync.
// The live values have already changed. Use errors.As to distinguish this from rejection.
type SyncError struct{ Err error }

// Error includes the underlying synchronization failure.
func (e *SyncError) Error() string {
	return "configuration committed but file sync failed: " + e.Err.Error()
}

// Unwrap preserves the Core error code.
func (e *SyncError) Unwrap() error { return e.Err }
