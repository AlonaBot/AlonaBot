package config

// Change 提供本次热更新的独立只读快照，回调成功后 SDK 发布 New。
type Change struct {
	PreviousRevision uint64
	Revision         uint64
	Old              Values
	New              Values
	ChangedPaths     []string
}
