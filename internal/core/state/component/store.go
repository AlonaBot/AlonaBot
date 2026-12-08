// Package component 持久化组件安装、代次、配置与运行状态。
//
// [Install] 保存安装身份，[Store.Active] 读取当前代次，[Journal] 记录候选操作的阶段与资源引用。
// [Store.LockPlugin] 串行化同一插件的管理操作。状态库读写遵循 docs/agent/standards/state-store.md。
package component

import (
	"sync"

	"gorm.io/gorm"
)

// Store 通过 Core 共享的数据库连接访问组件记录，并持有逐插件操作锁。
type Store struct {
	db *gorm.DB

	mu      sync.Mutex
	pluginM map[string]*sync.Mutex // 由 mu 保护，按插件 ID 惰性创建，不回收。
}

// New 绑定已经打开的状态库连接。
func New(db *gorm.DB) *Store {
	return &Store{db: db, pluginM: map[string]*sync.Mutex{}}
}
