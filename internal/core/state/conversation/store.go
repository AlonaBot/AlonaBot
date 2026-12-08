// Package conversation 持久化组件的会话条目和读取历史摘要。
//
// 会话服务提供可信插件身份和会话键，本包原样保存提交的 JSON。状态库读写遵循 docs/agent/standards/state-store.md。
//
// # 包的组成
//
// [Entry] 保存序号和 JSON，[Summary] 汇总一段会话。[Store.Append] 追加条目，[Store.List] 按序读取，[Store.Summaries] 列出非空会话，[Store.Clear] 清除指定会话。
package conversation

import "gorm.io/gorm"

// Store 通过 Core 共享的数据库连接访问本包的记录。
type Store struct {
	db *gorm.DB
}

// New 绑定已经打开的状态库连接。
func New(db *gorm.DB) *Store {
	return &Store{db: db}
}
