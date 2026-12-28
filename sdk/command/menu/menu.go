// Package menu manages platform command menus by adapter instance.
//
// # Menu calls
//
// Pass a context for an active component and the adapter instance ID. When
// instanceID is empty, Core uses the instance on the event of a live parent
// invocation, if available. Set instanceID explicitly from background work or
// when the handler's event has no instance.
//
// Core checks the plugin's access to the instance and, for scoped operations,
// checks the plugin's profile and chat access for the requested scope.
//
//   - Core returns [errcode.Unsupported] if it finds no worker with scoped
//     menu support for the selected instance, including when no instance was selected.
//   - [errcode.PermissionDenied] means the plugin lacks menu access.
//   - [errcode.FailedPrecondition] covers an inactive plugin Session, an inactive
//     chat, or a set or delete before manual menus are ready.
//   - Core returns [errcode.Unavailable] if the selected worker has stopped.
//   - [errcode.InvalidArgument] covers invalid scope, language, or menu entries.
//     See [Spec] for their constraints.
//
// Menu calls also propagate Adapter errors, including [errcode.Unsupported]
// and [errcode.Unavailable] when the worker is still running.
//
// See [Platform command menus].
//
// [Platform command menus]: https://alonabot.github.io/en/docs/tutorial/commands#platform-command-menus
package menu

import (
	"context"

	contractcommand "github.com/AlonaBot/AlonaBot/contracts/command"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"github.com/AlonaBot/AlonaBot/sdk/internal/convert"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
)

// ScopeType selects the audience for a platform command menu.
type ScopeType = convert.CommandMenuScopeType

const (
	// Default selects the adapter instance's default menu.
	Default = convert.MenuDefault
	// Chat selects a menu shared by a chat.
	Chat = convert.MenuChat
	// Administrators targets the chat administrator menu. Only Telegram supports this scope among the official adapters.
	Administrators = convert.MenuAdministrators
	// Member targets a specific chat member. Only Telegram supports this scope among the official adapters.
	Member = convert.MenuMember
)

// Scope selects a chat, its administrators or one member. Topics share the same chat menu.
type Scope = convert.CommandMenuScope

// Item contains a command and its description in the menu's language.
type Item = convert.CommandMenuEntry

// Spec holds all entries at one scope and language. Use a type-qualified
// ChatID such as "group:-100123456" without a topic. A member scope also requires
// UserID. Core reserves [Default] for itself. LanguageCode is empty for the
// platform default or two lowercase ASCII letters. Core rejects invalid scopes,
// language codes or entries with INVALID_ARGUMENT.
//
// A write accepts up to 100 commands. Each name must be unique and contain 1 to
// 32 lowercase ASCII letters, digits or underscores. Each description must be
// nonempty valid UTF-8. Adapters apply their platform's description length limit.
type Spec = convert.CommandMenu

// Mode selects who manages the platform command menu.
type Mode = contractcommand.Mode

const (
	// ModeAuto lets Core synchronize menus.
	ModeAuto Mode = contractcommand.ModeAuto
	// ModeManual lets plugins manage menus.
	ModeManual Mode = contractcommand.ModeManual
)

// Position identifies the last successful write to a scope and language, including its mode and plugin owner.
type Position struct {
	Scope         Scope
	LanguageCode  string
	Mode          Mode
	OwnerPluginID string
}

// State reports menu mode, readiness, the last sync error and persisted positions for an adapter instance.
type State struct {
	AutoSyncCommands       bool
	ClearCommandsOnDisable bool
	Ready                  bool
	LastError              string
	Positions              []Position
}

// Set replaces the entire menu and makes the current plugin its owner on success.
//
// Replace the default-language menu for one chat.
//
//	return menu.Set(ctx, instanceID, menu.Spec{
//		Scope: menu.Scope{Type: menu.Chat, ChatID: "group:-100123456"},
//		Commands: []menu.Item{{Name: "help", Description: "Show available commands"}},
//	})
//
// Give one member a separate menu for their language.
//
//	return menu.Set(ctx, instanceID, menu.Spec{
//		Scope: menu.Scope{Type: menu.Member, ChatID: "group:-100123456", UserID: "42"},
//		LanguageCode: "es",
//		Commands:     []menu.Item{{Name: "status", Description: "Ver el estado"}},
//	})
//
// Set requires a ready instance in manual mode and permission to manage the
// target. Among the official adapters, Telegram supports scoped menus. See [Spec]
// for the scope, language and entry rules. See Menu calls in the package
// documentation for instance selection and shared errors.
//
// See [Platform command menus].
//
// [Platform command menus]: https://alonabot.github.io/en/docs/tutorial/commands#platform-command-menus
func Set(ctx context.Context, instanceID string, menu Spec) error {
	_, err := menuCall(ctx, instanceID, "set", menu)
	return err
}

// Get reads the platform's current command menu and preserves any partial entries with the error.
//
//	scope := menu.Scope{Type: menu.Chat, ChatID: "group:-100123456"}
//	items, err := menu.Get(ctx, instanceID, scope, "")
//
// An empty languageCode selects the platform default. See Menu calls in the
// package documentation for instance selection and shared errors.
//
// See [Platform command menus].
//
// [Platform command menus]: https://alonabot.github.io/en/docs/tutorial/commands#platform-command-menus
func Get(ctx context.Context, instanceID string, scope Scope, languageCode string) ([]Item, error) {
	response, err := menuCall(ctx, instanceID, "get", Spec{Scope: scope, LanguageCode: languageCode})
	return convert.MenuFromProto(&pb.CommandMenu{Commands: response.GetCommands()}).Commands, err
}

// Delete deletes the platform command menu at the given scope and language.
//
//	scope := menu.Scope{Type: menu.Chat, ChatID: "group:-100123456"}
//	err := menu.Delete(ctx, instanceID, scope, "")
//
// Core permits deletion only once the instance is ready in manual mode.
// An empty languageCode selects the platform default. See Menu calls in the
// package documentation for instance selection and shared errors.
//
// See [Platform command menus].
//
// [Platform command menus]: https://alonabot.github.io/en/docs/tutorial/commands#platform-command-menus
func Delete(ctx context.Context, instanceID string, scope Scope, languageCode string) error {
	_, err := menuCall(ctx, instanceID, "delete", Spec{Scope: scope, LanguageCode: languageCode})
	return err
}

// Status reads the persisted platform command menu state.
//
//	status, err := menu.Status(ctx, instanceID)
//
// It reads Core's snapshot without querying the platform or triggering a sync.
// See Menu calls in the package documentation for instance selection and errors.
//
// See [Platform command menus].
//
// [Platform command menus]: https://alonabot.github.io/en/docs/tutorial/commands#platform-command-menus
func Status(ctx context.Context, instanceID string) (State, error) {
	response, err := menuCall(ctx, instanceID, "status", Spec{})
	if err != nil {
		return State{}, err
	}
	out := State{AutoSyncCommands: response.GetConfig().GetAutoSyncCommands(), ClearCommandsOnDisable: response.GetConfig().GetClearCommandsOnDisable(), Ready: response.Ready, LastError: response.LastError}
	for _, position := range response.Positions {
		menu := convert.MenuFromProto(&pb.CommandMenu{Scope: position.Scope, LanguageCode: position.LanguageCode})
		out.Positions = append(out.Positions, Position{Scope: menu.Scope, LanguageCode: menu.LanguageCode, Mode: Mode(position.Mode), OwnerPluginID: position.OwnerPluginId})
	}
	return out, nil
}

// Sync resynchronizes platform command menus for an instance.
//
//	err := menu.Sync(ctx, instanceID)
//
// Automatic mode rebuilds active chat and managed default menus. Manual mode
// reconciles existing menus and notifies eligible subscribers. Core checks
// menu access and skips notifications already delivered for the current plugin
// Session (or generation when no Session is active) and chat or account.
// A successful sync can produce no new notification.
//
// See Menu calls in the package documentation for instance selection and errors.
//
// See [Platform command menus].
//
// [Platform command menus]: https://alonabot.github.io/en/docs/tutorial/commands#platform-command-menus
func Sync(ctx context.Context, instanceID string) error {
	_, err := menuCall(ctx, instanceID, "sync", Spec{})
	return err
}

// menuCall sends a menu operation to Core and preserves any decoded response alongside the call error.
func menuCall(ctx context.Context, instanceID, operation string, menu Spec) (*pb.CommandMenuResponse, error) {
	return registry.Proto[*pb.CommandMenuRequest, *pb.CommandMenuResponse](wire.ServiceCommandMenu).Call(ctx, &pb.CommandMenuRequest{InstanceId: instanceID, Operation: operation, Menu: convert.MenuToProto(menu)})
}
