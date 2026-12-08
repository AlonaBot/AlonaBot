// Package button 持久化按钮 token 及其路由和确认记录绑定。
//
// 按钮服务核对点击与目标、路由和代次的绑定。状态库读写遵循 docs/agent/standards/state-store.md。
//
// # 包的组成
//
// [Token] 保存绑定和到期时刻。[Store.Put] 批量写入映射，[Store.Get] 按 token 读取，[Store.RevokeConfirmTokens] 撤销确认记录的 token。
package button

import "gorm.io/gorm"

// Store 通过 Core 共享的数据库连接访问本包的记录。
type Store struct {
	db *gorm.DB
}

// New 绑定已经打开的状态库连接。
func New(db *gorm.DB) *Store {
	return &Store{db: db}
}
