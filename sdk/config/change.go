package config

// Change holds independent read-only snapshots for a hot update. The SDK publishes New after the callback succeeds.
type Change struct {
	PreviousRevision uint64
	Revision         uint64
	Old              Values
	New              Values
	ChangedPaths     []string
}
