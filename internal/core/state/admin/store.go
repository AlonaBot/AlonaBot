// Package admin 持久化管理员凭据和登录会话。
//
// 认证服务读取凭据代次和会话期限，并据此判定访问资格。状态库读写遵循 docs/agent/standards/state-store.md。
//
// # 包的组成
//
// [Credential] 和 [Session] 记录认证状态。[Store.InitToken] 初始化凭据，[Store.ResetToken] 更换凭据并撤销现有会话，[Store.CreateSession] 新建会话记录。
package admin

import "gorm.io/gorm"

// Store 通过 Core 共享的数据库连接访问本包的记录。
type Store struct {
	db *gorm.DB
}

// New 绑定已经打开的状态库连接。
func New(db *gorm.DB) *Store {
	return &Store{db: db}
}
