// Package policy 持久化命令策略、全局拒绝和工具策略。
//
// 策略服务从持久化覆盖计算实际准入，根状态库在写入工具策略时核对安装记录。状态库读写遵循 docs/agent/standards/state-store.md。
//
// # 包的组成
//
// [Command] 和 [GlobalDeny] 记录命令覆盖和拒绝项。[Store.CommandSnapshot] 在同一快照中先检查全局拒绝，未命中时读取命令覆盖。
// [Tool] 记录工具覆盖，[Store.GetTool] 读取覆盖，[SetTool] 将更新加入调用方事务。
package policy

import "gorm.io/gorm"

// Store 通过 Core 共享的数据库连接访问本包的记录。
type Store struct {
	db *gorm.DB
}

// New 绑定已经打开的状态库连接。
func New(db *gorm.DB) *Store {
	return &Store{db: db}
}
