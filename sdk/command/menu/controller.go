package menu

import "github.com/AlonaBot/AlonaBot/sdk/internal/adapterhost"

// LocalizedItem describes a root command with plain-text descriptions keyed by locale.
type LocalizedItem = adapterhost.CommandMenuItem

// Synchronizer replaces the instance's command menu with the supplied
// snapshot. An empty list clears it. Commands are not incremental updates.
//
// See [Platform command menus].
//
// [Platform command menus]: https://alonabot.github.io/en/docs/develop/adapter-messaging#platform-command-menus
type Synchronizer = adapterhost.CommandSynchronizer

// Config reports whether Core syncs menus and whether leaving automatic mode clears them.
type Config = adapterhost.CommandMenuConfig

// Controller reads and changes menus at one scope and language
// at a time. Core serializes its menu operations and records ownership only
// after a successful write. Return platform errors together with any entries
// already read rather than treating a failed read as an empty menu.
//
// See [Platform command menus].
//
// [Platform command menus]: https://alonabot.github.io/en/docs/develop/adapter-messaging#platform-command-menus
type Controller = adapterhost.CommandMenuController
