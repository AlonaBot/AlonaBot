package config

// Change holds independent read-only snapshots for a hot update. The SDK publishes New after the callback succeeds.
type Change struct {
	PreviousRevision uint64
	Revision         uint64
	Old              Config
	New              Config
	ChangedPaths     []string
}

// SyncError reports a failure after at least part of an update committed.
// Use errors.As to inspect the committed paths before retrying.
type SyncError struct {
	Err          error
	Revision     uint64   // Active base revision, unchanged for a preset-only write.
	ChangedPaths []string // Fields committed before the error.
}

// Error includes the cause of the partial failure.
func (e *SyncError) Error() string {
	return "configuration changes committed with an error: " + e.Err.Error()
}

// Unwrap preserves the Core error code.
func (e *SyncError) Unwrap() error { return e.Err }
