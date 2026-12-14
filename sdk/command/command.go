// Package command lists available commands and manages platform command menus.
//
// [List] returns entries Core filters and localizes for the current handler.
// [SetMenu], [GetMenu], [DeleteMenu], [MenuStatus] and [SyncMenu] manage menus by instance.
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
//     See [Menu] for their constraints.
//
// Menu calls also propagate Adapter errors, including [errcode.Unsupported]
// and [errcode.Unavailable] when the worker is still running.
//
// See [Platform command menus].
//
// [Platform command menus]: https://alonabot.github.io/en/docs/tutorial/commands#platform-command-menus
package command

import (
	"context"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
)

// Entry describes a discoverable command, its owning route and localized labels.
type Entry struct {
	PluginID, RouteID             string
	PluginName, PluginDescription string
	Path                          []string   // Full token path of the effective primary name.
	Aliases                       [][]string // Unshadowed aliases in configuration order.
	Description                   string     // Empty when the route declares no description.
	Params                        []Param
}

// Param describes a declared command argument.
type Param struct {
	Name     string
	Optional bool
	RawTail  bool // Receives the remaining text as declared by the builder's RawTail method.
}

// List returns commands available to the current actor in the current chat, sorted by primary path.
// If any provider fails its availability check, List returns an error and no entries.
//
//	entries, err := command.List(c)
//
// Pass the context of a running handler. A background or expired handler context returns [errcode.FailedPrecondition].
func List(ctx context.Context) ([]Entry, error) {
	if _, active := registry.Parent(ctx); !active {
		return nil, &sdk.Error{Code: errcode.FailedPrecondition, Message: "command list requires an active handler context"}
	}
	result, err := registry.Proto[*pb.CommandListRequest, *pb.CommandListResponse](wire.ServiceCommandList).Call(ctx, &pb.CommandListRequest{})
	if err != nil {
		return nil, err
	}
	entries := make([]Entry, 0, len(result.GetCommands()))
	for _, info := range result.GetCommands() {
		entry := Entry{PluginID: info.GetPluginId(), RouteID: info.GetRouteId(), Path: info.GetPath(), Description: info.GetDescription(), PluginName: info.GetPluginName(), PluginDescription: info.GetPluginDescription()}
		for _, param := range info.GetParams() {
			entry.Params = append(entry.Params, Param{Name: param.GetName(), Optional: param.GetOptional(), RawTail: param.GetVariadic()})
		}
		for _, alias := range info.GetAliases() {
			entry.Aliases = append(entry.Aliases, alias.GetPath())
		}
		entries = append(entries, entry)
	}
	return entries, nil
}
