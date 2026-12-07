package command

import (
	"context"

	contractcommand "github.com/AlonaBot/AlonaBot/contracts/command"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk/internal/convert"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
)

// MenuScopeType 指定命令菜单的位置类别。
type MenuScopeType = convert.CommandMenuScopeType

const (
	// MenuDefault 定位实例默认菜单。
	MenuDefault = convert.MenuDefault
	// MenuChat 定位聊天菜单。
	MenuChat = convert.MenuChat
	// MenuAdministrators targets the chat administrator menu. Only Telegram supports this scope among the official adapters.
	MenuAdministrators = convert.MenuAdministrators
	// MenuMember targets a specific chat member. Only Telegram supports this scope among the official adapters.
	MenuMember = convert.MenuMember
)

// Scope 定位 chat、chat_administrators 或 chat_member；话题共用聊天菜单。
type Scope = convert.CommandMenuScope

// Item 保存一个命令及当前语言的说明。
type Item = convert.CommandMenuEntry

// Menu 保存整份菜单；LanguageCode 为空表示平台缺省语言。
type Menu = convert.CommandMenu

// Mode 指定命令菜单的管理模式。
type Mode = contractcommand.Mode

const (
	// ModeAuto 由 Core 自动同步菜单。
	ModeAuto Mode = contractcommand.ModeAuto
	// ModeManual 由插件手动管理菜单。
	ModeManual Mode = contractcommand.ModeManual
)

// Position 返回最后成功写入的位置、模式与整份菜单的插件所有者。
type Position struct {
	Scope         Scope
	LanguageCode  string
	Mode          Mode
	OwnerPluginID string
}

// State 返回实例模式、就绪状态、上次同步错误与已持久化位置。
type State struct {
	AutoSyncCommands       bool
	ClearCommandsOnDisable bool
	Ready                  bool
	LastError              string
	Positions              []Position
}

// Set replaces the entire menu and makes the current plugin its owner on success.
//
//	err := command.Set(ctx, instanceID, menu)
//
// Only Telegram supports manual command menus among the official adapters.
// Core rejects writes while the instance is in automatic mode.
func Set(ctx context.Context, instanceID string, menu Menu) error {
	_, err := menuCall(ctx, instanceID, "set", menu)
	return err
}

// Get 读取平台当前菜单，同时保留部分条目与平台、传输错误。
func Get(ctx context.Context, instanceID string, scope Scope, languageCode string) ([]Item, error) {
	response, err := menuCall(ctx, instanceID, "get", Menu{Scope: scope, LanguageCode: languageCode})
	return convert.MenuFromProto(&pb.CommandMenu{Commands: response.GetCommands()}).Commands, err
}

// Delete 删除明确指定的 scope 与 language；仅手动模式允许。
func Delete(ctx context.Context, instanceID string, scope Scope, languageCode string) error {
	_, err := menuCall(ctx, instanceID, "delete", Menu{Scope: scope, LanguageCode: languageCode})
	return err
}

// Status 读取 Core 保存的状态，不查询远端或启动额外同步。
func Status(ctx context.Context, instanceID string) (State, error) {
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

// Sync 在自动模式全量重建活跃聊天及受管 default 菜单；手动模式重新处理清理与就绪通知。
func Sync(ctx context.Context, instanceID string) error {
	_, err := menuCall(ctx, instanceID, "sync", Menu{})
	return err
}

// menuCall 以当前调用身份向 Core 提交实例菜单操作，返回完整协议响应。
func menuCall(ctx context.Context, instanceID, operation string, menu Menu) (*pb.CommandMenuResponse, error) {
	return registry.Proto[*pb.CommandMenuRequest, *pb.CommandMenuResponse](wire.ServiceCommandMenu).Call(ctx, &pb.CommandMenuRequest{InstanceId: instanceID, Operation: operation, Menu: convert.MenuToProto(menu)})
}
