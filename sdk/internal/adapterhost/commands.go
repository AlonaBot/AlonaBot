package adapterhost

import (
	"context"

	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/convert"
)

// CommandMenuItem describes a root command with plain-text descriptions keyed by locale.
type CommandMenuItem = convert.CommandMenuItem

// CommandSynchronizer replaces the instance's command menu. An empty list clears it.
type CommandSynchronizer interface {
	SyncCommands(ctx context.Context, commands []CommandMenuItem) *errcode.Error
}

// CommandMenuConfig reports whether Core syncs menus and whether leaving automatic mode clears them.
type CommandMenuConfig = convert.CommandMenuConfig

// CommandMenuScope selects the default, chat, chat administrator or individual member menu.
type CommandMenuScope = convert.CommandMenuScope

// CommandMenuEntry contains a command name and its description in the menu's language.
type CommandMenuEntry = convert.CommandMenuEntry

// CommandMenu holds the full list of commands at one scope and language.
type CommandMenu = convert.CommandMenu

// CommandMenuController provides platform operations for a single menu scope and language. Core serializes menu operations.
// Return any platform error and preserve entries already read. Core records ownership only after a successful write.
type CommandMenuController interface {
	CommandMenuConfig() CommandMenuConfig
	SetCommandMenu(ctx context.Context, menu CommandMenu) *errcode.Error
	GetCommandMenu(ctx context.Context, scope CommandMenuScope, languageCode string) ([]CommandMenuEntry, *errcode.Error)
	DeleteCommandMenu(ctx context.Context, scope CommandMenuScope, languageCode string) *errcode.Error
}
