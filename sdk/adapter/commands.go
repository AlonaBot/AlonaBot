package adapter

import "github.com/AlonaBot/AlonaBot/sdk/internal/adapterhost"

// CommandMenuItem describes a root command with plain-text descriptions keyed by locale.
type CommandMenuItem = adapterhost.CommandMenuItem

// CommandSynchronizer replaces the instance's command menu. An empty list clears it.
type CommandSynchronizer = adapterhost.CommandSynchronizer

// CommandMenuConfig reports whether Core syncs menus and whether leaving automatic mode clears them.
type CommandMenuConfig = adapterhost.CommandMenuConfig

// CommandMenuScope selects the default, chat, chat administrator or individual member menu.
type CommandMenuScope = adapterhost.CommandMenuScope

// CommandMenuEntry contains a command name and its description in the menu's language.
type CommandMenuEntry = adapterhost.CommandMenuEntry

// CommandMenu holds the full list of commands at one scope and language.
type CommandMenu = adapterhost.CommandMenu

// CommandMenuController provides platform operations for a single menu scope and language. Core serializes menu operations.
// Return any platform error and preserve entries already read. Core records ownership only after a successful write.
type CommandMenuController = adapterhost.CommandMenuController
