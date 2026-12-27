package config

// Change holds independent read-only snapshots for a hot update. The SDK publishes New after the callback succeeds.
type Change struct {
	PreviousRevision uint64
	Revision         uint64
	Old              Config
	New              Config
	ChangedPaths     []string
}

// UpdateResult describes a committed base configuration, including when a
// subsequent snapshot file write fails. Revision is zero without confirmation.
type UpdateResult struct {
	Revision     uint64
	ChangedPaths []string
	Changed      bool
}
