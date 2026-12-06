// Package tool 注册、列出和调用工具，并在有效 Handler 内请求用户确认。
package tool

// Default 指定工具未被管理策略覆盖时的调用方式。
type Default int

const (
	// DefaultAllow 允许工具调用直接执行。
	DefaultAllow Default = iota
	// DefaultConfirm 要求工具调用先取得用户确认。
	DefaultConfirm
)

// Access 指定工具的直接调用范围，零值为 AccessPrivate。
type Access int

const (
	// AccessPrivate 只允许本插件调用。
	AccessPrivate Access = iota
	// AccessAllowlist 允许本插件和允许名单中的插件调用。
	AccessAllowlist
	// AccessPublic 允许已启用的插件调用。
	AccessPublic
)
