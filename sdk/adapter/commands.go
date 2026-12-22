package adapter

import "github.com/AlonaBot/AlonaBot/sdk/internal/adapterhost"

// CommandMenuItem describes a root command with plain-text descriptions keyed by locale.
type CommandMenuItem = adapterhost.CommandMenuItem

// CommandSynchronizer replaces the instance's command menu with the supplied
// snapshot. An empty list clears it. Commands are not incremental updates.
//
// See [Platform command menus].
//
// [Platform command menus]: https://alonabot.github.io/en/docs/develop/adapter-messaging#platform-command-menus
type CommandSynchronizer = adapterhost.CommandSynchronizer

// CommandMenuConfig reports whether Core syncs menus and whether leaving automatic mode clears them.
type CommandMenuConfig = adapterhost.CommandMenuConfig

// CommandMenuScope selects a default, chat, administrator, or member menu.
// ChatID is type-qualified and must not include a topic.
type CommandMenuScope = adapterhost.CommandMenuScope

// CommandMenuEntry contains a command name and its description in the menu's language.
type CommandMenuEntry = adapterhost.CommandMenuEntry

// CommandMenu holds the full list of commands at one scope and language.
type CommandMenu = adapterhost.CommandMenu

// CommandMenuController reads and changes menus at one scope and language
// at a time. Core serializes its menu operations and records ownership only
// after a successful write. Return platform errors together with any entries
// already read rather than treating a failed read as an empty menu.
//
// See [Platform command menus].
//
// [Platform command menus]: https://alonabot.github.io/en/docs/develop/adapter-messaging#platform-command-menus
type CommandMenuController = adapterhost.CommandMenuController
