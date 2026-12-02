// Package command 定义 Core 与 SDK 共用的字符串取值契约。
package command

// Mode 指定命令菜单的管理模式。
type Mode string

const (
	// ModeAuto 由 Core 自动同步菜单。
	ModeAuto Mode = "auto"
	// ModeManual 由插件手动管理菜单。
	ModeManual Mode = "manual"
)

// MenuScopeType 指定命令菜单的位置类别。
type MenuScopeType string

const (
	// MenuDefault 定位实例默认菜单。
	MenuDefault MenuScopeType = "default"
	// MenuChat 定位聊天菜单。
	MenuChat MenuScopeType = "chat"
	// MenuAdministrators 定位聊天管理员菜单。
	MenuAdministrators MenuScopeType = "chat_administrators"
	// MenuMember 定位聊天成员菜单。
	MenuMember MenuScopeType = "chat_member"
)
