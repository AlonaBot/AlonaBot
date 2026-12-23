package command

import (
	"context"

	contractcommand "github.com/AlonaBot/AlonaBot/contracts/command"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk/internal/convert"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
)

// MenuScopeType selects the audience for a platform command menu.
type MenuScopeType = convert.CommandMenuScopeType

const (
	// MenuDefault selects the adapter instance's default menu.
	MenuDefault = convert.MenuDefault
	// MenuChat selects a menu shared by a chat.
	MenuChat = convert.MenuChat
	// MenuAdministrators targets the chat administrator menu. Only Telegram supports this scope among the official adapters.
	MenuAdministrators = convert.MenuAdministrators
	// MenuMember targets a specific chat member. Only Telegram supports this scope among the official adapters.
	MenuMember = convert.MenuMember
)

// Scope selects a chat, its administrators or one member. Topics share the same chat menu.
type Scope = convert.CommandMenuScope

// Item contains a command and its description in the menu's language.
type Item = convert.CommandMenuEntry

// Menu holds all entries at one scope and language. Use a type-qualified
// ChatID such as "group:-100123456" without a topic. A member scope also requires
// UserID. Core reserves [MenuDefault] for itself. LanguageCode is empty for the
// platform default or two lowercase ASCII letters. Core rejects invalid scopes,
// language codes or entries with INVALID_ARGUMENT.
//
// A manual write accepts up to 100 commands. Each name must be unique and contain 1 to
// 32 lowercase ASCII letters, digits or underscores. Each description must be
// valid UTF-8 and contain 1 to 256 Unicode code points. For automatic menus,
// Core shortens longer descriptions to the first 255 code points followed by “…”.
type Menu = convert.CommandMenu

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

// SetMenu replaces the entire menu and makes the current plugin its owner on success.
//
// Replace the default-language menu for one chat.
//
//	return command.SetMenu(ctx, instanceID, command.Menu{
//		Scope: command.Scope{Type: command.MenuChat, ChatID: "group:-100123456"},
//		Commands: []command.Item{{Name: "help", Description: "Show available commands"}},
//	})
//
// Give one member a separate menu for their language.
//
//	return command.SetMenu(ctx, instanceID, command.Menu{
//		Scope: command.Scope{Type: command.MenuMember, ChatID: "group:-100123456", UserID: "42"},
//		LanguageCode: "es",
//		Commands:     []command.Item{{Name: "status", Description: "Ver el estado"}},
//	})
//
// SetMenu requires a ready instance in manual mode and permission to manage the
// target. Among the official adapters, Telegram supports scoped menus. See [Menu]
// for the scope, language and entry rules. See Menu calls in the package
// documentation for instance selection and shared errors.
func SetMenu(ctx context.Context, instanceID string, menu Menu) error {
	_, err := menuCall(ctx, instanceID, "set", menu)
	return err
}

// GetMenu reads the platform's current command menu and preserves any partial entries with the error.
//
//	scope := command.Scope{Type: command.MenuChat, ChatID: "group:-100123456"}
//	items, err := command.GetMenu(ctx, instanceID, scope, "")
//
// An empty languageCode selects the platform default. See Menu calls in the
// package documentation for instance selection and shared errors.
func GetMenu(ctx context.Context, instanceID string, scope Scope, languageCode string) ([]Item, error) {
	response, err := menuCall(ctx, instanceID, "get", Menu{Scope: scope, LanguageCode: languageCode})
	return convert.MenuFromProto(&pb.CommandMenu{Commands: response.GetCommands()}).Commands, err
}

// DeleteMenu deletes the platform command menu at the given scope and language.
//
//	scope := command.Scope{Type: command.MenuChat, ChatID: "group:-100123456"}
//	err := command.DeleteMenu(ctx, instanceID, scope, "")
//
// Core permits deletion only once the instance is ready in manual mode.
// An empty languageCode selects the platform default. See Menu calls in the
// package documentation for instance selection and shared errors.
func DeleteMenu(ctx context.Context, instanceID string, scope Scope, languageCode string) error {
	_, err := menuCall(ctx, instanceID, "delete", Menu{Scope: scope, LanguageCode: languageCode})
	return err
}

// MenuStatus reads the persisted platform command menu state.
//
//	status, err := command.MenuStatus(ctx, instanceID)
//
// It reads Core's snapshot without querying the platform or triggering a sync.
// See Menu calls in the package documentation for instance selection and errors.
func MenuStatus(ctx context.Context, instanceID string) (State, error) {
	response, err := menuCall(ctx, instanceID, "status", Menu{})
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

// SyncMenu resynchronizes platform command menus for an instance.
//
//	err := command.SyncMenu(ctx, instanceID)
//
// Automatic mode rebuilds active chat and managed default menus. Manual mode
// reconciles existing menus and notifies eligible subscribers. Core checks
// menu access and skips notifications already delivered for the current plugin
// Session (or generation when no Session is active) and chat or account.
// A successful sync can produce no new notification.
//
// See Menu calls in the package documentation for instance selection and errors.
func SyncMenu(ctx context.Context, instanceID string) error {
	_, err := menuCall(ctx, instanceID, "sync", Menu{})
	return err
}

// menuCall sends a menu operation to Core and preserves any decoded response alongside the call error.
func menuCall(ctx context.Context, instanceID, operation string, menu Menu) (*pb.CommandMenuResponse, error) {
	return registry.Proto[*pb.CommandMenuRequest, *pb.CommandMenuResponse](wire.ServiceCommandMenu).Call(ctx, &pb.CommandMenuRequest{InstanceId: instanceID, Operation: operation, Menu: convert.MenuToProto(menu)})
}
