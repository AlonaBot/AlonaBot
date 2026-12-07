// Package event 声明标准事件、Adapter 扩展事件和 Core 消息过滤条件。
package event

import (
	"fmt"
	"reflect"

	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// Type 绑定事件名及 Handler 的载荷类型，零值在 Run 收集注册时被拒绝。
type Type struct {
	name    string
	payload reflect.Type
	version uint32
	adapter bool
}

// Name 返回事件的完整名称。
func (e Type) Name() string { return e.name }

// Version 返回 Adapter 扩展事件的版本，标准事件返回 0。
func (e Type) Version() uint32 { return e.version }

const (
	// MessageCreatedName 标识新消息标准事件，供订阅与 Adapter 构造共同使用。
	MessageCreatedName = "message.created"
	// MessageEditedName 标识消息编辑标准事件。
	MessageEditedName = "message.edited"
	// MessageDeletedName 标识消息删除标准事件。
	MessageDeletedName = "message.deleted"
	// ButtonClickedName 标识按钮点击标准事件。
	ButtonClickedName = "button.clicked"
	// MemberJoinedName 标识成员加入标准事件。
	MemberJoinedName = "member.joined"
	// MemberLeftName 标识成员离开标准事件。
	MemberLeftName = "member.left"
	// ReactionAddedName 标识消息回应标准事件。
	ReactionAddedName = "reaction.added"
)

var (
	// MessageCreated 绑定新消息事件与 [message.CreatedPayload]。
	MessageCreated = Type{name: MessageCreatedName, payload: reflect.TypeFor[*message.CreatedPayload]()}
	// MessageEdited binds the edited-message event to [message.EditedPayload]. Only Telegram emits it among the official adapters.
	MessageEdited = Type{name: MessageEditedName, payload: reflect.TypeFor[*message.EditedPayload]()}
	// MessageDeleted binds the deletion event to [message.DeletedPayload]. Only OneBot 11 emits it among the official adapters.
	MessageDeleted = Type{name: MessageDeletedName, payload: reflect.TypeFor[*message.DeletedPayload]()}
	// ButtonClicked 绑定按钮点击事件与 [message.ButtonClickedPayload]。
	ButtonClicked = Type{name: ButtonClickedName, payload: reflect.TypeFor[*message.ButtonClickedPayload]()}
	// MemberJoined binds the join event to [message.MemberPayload]. Telegram and OneBot 11 emit it.
	MemberJoined = Type{name: MemberJoinedName, payload: reflect.TypeFor[*message.MemberPayload]()}
	// MemberLeft binds the departure event to [message.MemberPayload]. Telegram and OneBot 11 emit it.
	MemberLeft = Type{name: MemberLeftName, payload: reflect.TypeFor[*message.MemberPayload]()}
	// ReactionAdded binds the new-reaction event to [message.ReactionAddedPayload]. Only Telegram emits it among the official adapters.
	ReactionAdded = Type{name: ReactionAddedName, payload: reflect.TypeFor[*message.ReactionAddedPayload]()}
	// Scheduled 绑定定时任务事件与 [message.ScheduledPayload]。
	Scheduled = Type{name: "scheduled", payload: reflect.TypeFor[*message.ScheduledPayload]()}
	// BotOnline 绑定机器人上线事件与 [message.BotOnlinePayload]。
	BotOnline = Type{name: "bot.online", payload: reflect.TypeFor[*message.BotOnlinePayload]()}
	// BotOffline 绑定机器人离线事件与 [message.BotOfflinePayload]。
	BotOffline = Type{name: "bot.offline", payload: reflect.TypeFor[*message.BotOfflinePayload]()}
	// CommandInvoked 通过 [message.CommandInvokedPayload] 观察 Core 命令执行结果。
	CommandInvoked = Type{name: "command.invoked", payload: reflect.TypeFor[*message.CommandInvokedPayload]()}
	// CommandMenuReady 通过 [message.CommandMenuReadyPayload] 通知手动菜单已就绪。
	CommandMenuReady = Type{name: "bot.command_menu_ready", payload: reflect.TypeFor[*message.CommandMenuReadyPayload]()}
)

// AdapterEvent 声明 Adapter 扩展事件，T 须为结构体，Handler 接收 *T。
func AdapterEvent[T any](name string, version uint32) Type {
	return Type{name: name, payload: reflect.TypeFor[*T](), version: version, adapter: true}
}

// Check 校验事件声明的名称、版本与载荷类型。
func (e Type) Check() error {
	if e.payload == nil {
		return fmt.Errorf("zero EventType")
	}

	if e.adapter {
		if !validate.IsAdapterEventType(e.name) || e.version == 0 || e.payload.Elem().Kind() != reflect.Struct {
			return fmt.Errorf("invalid AdapterEvent %q: expected a valid name, nonzero version and struct payload", e.name)
		}
	} else if !validate.IsEventType(e.name) {
		return fmt.Errorf("unknown event type %q", e.name)
	}
	return nil
}

// PayloadType 返回 Handler 接收的载荷类型。
func (e Type) PayloadType() reflect.Type { return e.payload }

// IsAdapter 返回事件是否来自 Adapter 扩展声明。
func (e Type) IsAdapter() bool { return e.adapter }
