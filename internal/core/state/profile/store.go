// Package profile 持久化 Profile、插件与平台覆盖、会话指定及访问名单。
//
// Profile 服务用持久化快照计算继承与覆盖并提供 Schema 校验。状态库读写遵循 docs/agent/standards/state-store.md。
//
// # 包的组成
//
// [Profile] 保存身份、创建顺序、平台覆盖和会话访问设置，[Snapshot] 汇总管理设置。[Store.Create] 创建或复制 Profile，[Store.PatchPlugin] 保存开关和 [Override]。
// [Assignment] 保存会话指定，[SessionAccess] 返回访问模式与名单，[Store.SessionProfileAccess] 按实际指定读取访问设置。
package profile

import "gorm.io/gorm"

// Store 通过 Core 共享的数据库连接访问本包的记录。
type Store struct {
	db *gorm.DB
}

// New 绑定已经打开的状态库连接。
func New(db *gorm.DB) *Store {
	return &Store{db: db}
}
