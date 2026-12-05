package adapter

import (
	"github.com/AlonaBot/AlonaBot/sdk/internal/convert"
)

// ActionScope 指定动作需要会话还是只需要账号实例。
type ActionScope int

const (
	// ActionScopeUnspecified 保留未声明的零值，注册时拒绝。
	ActionScopeUnspecified ActionScope = iota
	// ActionScopeChat 要求调用方提供会话。
	ActionScopeChat
	// ActionScopeAccount 只接收账号实例，执行时会话为空。
	ActionScopeAccount
)

// ActionDeclaration 保存 Action 从参数与结果的 Go 类型推导的声明。
type ActionDeclaration = convert.ActionDeclaration
