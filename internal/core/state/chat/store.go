// Package chat 持久化聊天目录、命令菜单和 Adapter 游标。
//
// Adapter 交付事件时推进游标并登记聊天，Router 据账号关系保存菜单状态。状态库读写遵循 docs/agent/standards/state-store.md。
//
// # 包的组成
//
// [Chat] 是目录条目，[Store.Get] 和 [Store.List] 提供查询。
// [Store.RecordAdapterUpdate] 原子保存同一平台更新的观察及可选游标，不负责内存事件队列；
// [Store.PutAdapterCursor] 处理没有事件的显式游标更新。
// [CommandMenuAccount]、[CommandMenuChat] 和 [CommandMenuPosition] 记录菜单模式、账号关系与位置归属。
package chat

import "gorm.io/gorm"

// Store 通过 Core 共享的数据库连接访问本包的记录。
type Store struct {
	db *gorm.DB
}

// New 绑定已经打开的状态库连接。
func New(db *gorm.DB) *Store {
	return &Store{db: db}
}
