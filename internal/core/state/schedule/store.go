// Package schedule 持久化静态调度状态和动态任务。
//
// 调度器从该状态恢复计划并执行任务，动态任务写入时在事务内核对配额。状态库读写遵循 docs/agent/standards/state-store.md。
//
// # 包的组成
//
// [Job] 记录静态任务的起点和暂停状态，通过 [Store.Jobs] 和 [Store.SaveJob] 读写。[Task] 保存动态实例，通过 [Store.Tasks]、[Store.SetTask] 和 [Store.DeleteTask] 管理。
package schedule

import "gorm.io/gorm"

// Store 通过 Core 共享的数据库连接访问本包的记录。
type Store struct {
	db *gorm.DB
}

// New 绑定已经打开的状态库连接。
func New(db *gorm.DB) *Store {
	return &Store{db: db}
}
