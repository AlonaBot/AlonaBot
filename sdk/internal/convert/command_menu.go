package convert

import (
	contractcommand "github.com/AlonaBot/AlonaBot/contracts/command"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
)

// CommandMenuScopeType identifies the audience of a platform command menu.
type CommandMenuScopeType = contractcommand.MenuScopeType

const (
	// MenuDefault selects the instance's default menu.
	MenuDefault CommandMenuScopeType = contractcommand.MenuDefault
	// MenuChat selects a chat menu.
	MenuChat CommandMenuScopeType = contractcommand.MenuChat
	// MenuAdministrators selects a chat administrator menu.
	MenuAdministrators CommandMenuScopeType = contractcommand.MenuAdministrators
	// MenuMember selects a menu for one chat member.
	MenuMember CommandMenuScopeType = contractcommand.MenuMember
)

// CommandMenuScope identifies the default menu or a menu for a chat, its administrators or one member. Core manages the default menu.
type CommandMenuScope struct {
	Type   CommandMenuScopeType
	ChatID string // Type-qualified chat ID without a topic.
	UserID string
}

// CommandMenuEntry contains a command name and its localized description.
type CommandMenuEntry struct {
	Name        string
	Description string
}

// CommandMenu contains the complete command list at one scope and language.
type CommandMenu struct {
	Scope        CommandMenuScope
	LanguageCode string
	Commands     []CommandMenuEntry
}

// CommandMenuConfig contains the adapter's automatic sync and cleanup settings.
type CommandMenuConfig struct {
	AutoSyncCommands       bool
	ClearCommandsOnDisable bool
}

// MenuToProto encodes the menu with independent entry storage.
func MenuToProto(menu CommandMenu) *pb.CommandMenu {
	out := &pb.CommandMenu{Scope: &pb.CommandMenuScope{Type: string(menu.Scope.Type), ChatId: menu.Scope.ChatID, UserId: menu.Scope.UserID}, LanguageCode: menu.LanguageCode}
	for _, entry := range menu.Commands {
		out.Commands = append(out.Commands, &pb.CommandMenuEntry{Name: entry.Name, Description: entry.Description})
	}
	return out
}

// MenuFromProto decodes an independent menu. A nil message gives the zero menu.
func MenuFromProto(menu *pb.CommandMenu) CommandMenu {
	out := CommandMenu{Scope: CommandMenuScope{Type: CommandMenuScopeType(menu.GetScope().GetType()), ChatID: menu.GetScope().GetChatId(), UserID: menu.GetScope().GetUserId()}, LanguageCode: menu.GetLanguageCode()}
	for _, entry := range menu.GetCommands() {
		out.Commands = append(out.Commands, CommandMenuEntry{Name: entry.GetName(), Description: entry.GetDescription()})
	}
	return out
}
