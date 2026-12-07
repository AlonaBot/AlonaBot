package convert

import (
	contractcommand "github.com/AlonaBot/AlonaBot/contracts/command"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
)

// CommandMenuScopeType 指定命令菜单的位置类别。
type CommandMenuScopeType = contractcommand.MenuScopeType

const (
	// MenuDefault 定位实例默认菜单。
	MenuDefault CommandMenuScopeType = contractcommand.MenuDefault
	// MenuChat 定位聊天菜单。
	MenuChat CommandMenuScopeType = contractcommand.MenuChat
	// MenuAdministrators 定位聊天管理员菜单。
	MenuAdministrators CommandMenuScopeType = contractcommand.MenuAdministrators
	// MenuMember 定位聊天成员菜单。
	MenuMember CommandMenuScopeType = contractcommand.MenuMember
)

// CommandMenuScope 定位聊天、管理员或指定成员的菜单；default 仅由 Core 管理。
type CommandMenuScope struct {
	Type   CommandMenuScopeType
	ChatID string // Type-qualified chat ID without a topic.
	UserID string
}

// CommandMenuEntry 保存一个命令及当前语言的说明。
type CommandMenuEntry struct {
	Name        string
	Description string
}

// CommandMenu 保存一个 scope 与 language 的完整命令集合。
type CommandMenu struct {
	Scope        CommandMenuScope
	LanguageCode string
	Commands     []CommandMenuEntry
}

// CommandMenuConfig 保存 Adapter 报告的自动同步与退出自动模式时的清理选项。
type CommandMenuConfig struct {
	AutoSyncCommands       bool
	ClearCommandsOnDisable bool
}

// MenuToProto 复制菜单及位置，避免共享可变切片。
func MenuToProto(menu CommandMenu) *pb.CommandMenu {
	out := &pb.CommandMenu{Scope: &pb.CommandMenuScope{Type: string(menu.Scope.Type), ChatId: menu.Scope.ChatID, UserId: menu.Scope.UserID}, LanguageCode: menu.LanguageCode}
	for _, entry := range menu.Commands {
		out.Commands = append(out.Commands, &pb.CommandMenuEntry{Name: entry.Name, Description: entry.Description})
	}
	return out
}

// MenuFromProto 复制远端菜单及位置。
func MenuFromProto(menu *pb.CommandMenu) CommandMenu {
	out := CommandMenu{Scope: CommandMenuScope{Type: CommandMenuScopeType(menu.GetScope().GetType()), ChatID: menu.GetScope().GetChatId(), UserID: menu.GetScope().GetUserId()}, LanguageCode: menu.GetLanguageCode()}
	for _, entry := range menu.GetCommands() {
		out.Commands = append(out.Commands, CommandMenuEntry{Name: entry.GetName(), Description: entry.GetDescription()})
	}
	return out
}
