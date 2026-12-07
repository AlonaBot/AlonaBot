package message

import (
	"time"

	contractmessage "github.com/AlonaBot/AlonaBot/contracts/message"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
)

// Actor 保存可信触发者及 Core 计算的权限集合。
type Actor struct {
	ExternalUserID, AdapterInstanceID, DisplayName, Locale string
	Permissions                                            []string
}

// Capability 保存平台公布的能力与版本。
type Capability struct {
	Name      string
	Version   uint32
	Supported bool
	TextLimit *TextLimit // nil 表示未声明文本上限。
}

// TextUnit 指定文本限额的计量单位。
type TextUnit int

const (
	TextUTF16CodeUnits    TextUnit = iota + 1 // TextUTF16CodeUnits 按 UTF-16 码元计数。
	TextUnicodeCodePoints                     // TextUnicodeCodePoints 按 Unicode 码点计数。
	TextBytes                                 // TextBytes 按 UTF-8 字节计数。
)

// TextLimit 声明单条文本的正整数上限与计量单位。
type TextLimit struct {
	Max  uint64   `json:"max"`
	Unit TextUnit `json:"unit"` // UTF-16 码元、Unicode 码点或 UTF-8 字节；声明限额时须指定。
}

// SourceKind 指定事件的来源类别。
type SourceKind int

const (
	SourceAdapter   SourceKind = iota + 1 // 平台 Adapter 来源。
	SourceScheduler                       // 调度器来源。
)

// ChatType 描述事件所在的会话类别。
type ChatType int

const (
	ChatUnspecified ChatType = iota // 平台未提供会话类型。
	ChatPrivate                     // 私聊。
	ChatGroup                       // 群聊。
	ChatChannel                     // A Telegram broadcast channel or a QQ channel chat with multiple participants.
)

// PlatformMessage 保存与事件关联的平台消息。
type PlatformMessage struct {
	PlatformMessageID string
	Chain             Chain
	MediaGroupID      string // Album identifier supplied only by Telegram among the official adapters. Empty when absent.
}

// Payload 限定标准事件和 Adapter 事件的载荷类型。
type Payload interface{ payload() }

// Event 保存一次入站事件；Handler 只读取本次调用的独立副本。
type Event struct {
	ID, Type                                string
	Source                                  SourceKind
	OccurredAt                              time.Time
	AdapterID, AdapterInstanceID, AccountID string
	Session                                 string
	ChatType                                ChatType
	ChatTitle                               string // 平台给出的会话显示名；空串表示未提供。
	Actor                                   *Actor
	Message                                 *PlatformMessage
	Payload                                 Payload
	Capabilities                            []Capability
	PlatformPayload                         []byte
	SourceEventID                           string
}

// Ref 返回创建、编辑、回应或按钮所在消息的句柄；其他事件返回空串。
func (e *Event) Ref() string {
	var id string
	switch p := e.Payload.(type) {
	case *CreatedPayload:
		id = p.PlatformMessageID
	case *EditedPayload:
		id = p.PlatformMessageID
	case *ReactionAddedPayload:
		id = p.PlatformMessageID
	case *ButtonClickedPayload:
		id = p.OriginPlatformMessageID
	}

	if id == "" || e.Session == "" {
		return ""
	}
	return Ref(e.Session, id)
}

// CreatedPayload 保存新消息内容及是否指向本机器人。
type CreatedPayload struct {
	PlatformMessageID string
	Chain             Chain
	ToMe              bool
}

// EditedPayload contains the edited message. Telegram supports this event.
type EditedPayload struct {
	PlatformMessageID string
	Chain             Chain
}

// DeletedPayload lists the deleted message IDs. OneBot 11 supports this event.
type DeletedPayload struct{ PlatformMessageIDs []string }

// ButtonClickedPayload carries the Core-validated button binding and the platform callback identifier.
type ButtonClickedPayload struct {
	ActionID                                   string
	ActionSchemaVersion                        uint32
	Value, CallbackID, OriginPlatformMessageID string
}

// MemberPayload identifies the member who joined or left. Telegram and OneBot 11 support these events.
type MemberPayload struct{ MemberExternalUserID string }

// ReactionAddedPayload identifies the message and its new reaction. Telegram supports this event.
type ReactionAddedPayload struct{ PlatformMessageID, Reaction string }

// CommandResult 记录命令调用的执行结果。
type CommandResult = contractmessage.CommandResult

const (
	// CommandOK 表示调用成功。
	CommandOK CommandResult = contractmessage.CommandOK
	// CommandError 表示调用失败。
	CommandError CommandResult = contractmessage.CommandError
	// CommandDenied 表示权限拒绝。
	CommandDenied CommandResult = contractmessage.CommandDenied
)

// CommandInvokedPayload 保存命令调用的身份与结果，不含参数和聊天内容。
type CommandInvokedPayload struct {
	PluginID, RouteID, CommandName string
	Result                         CommandResult
	DurationMS                     uint64 // Handler 调用耗时，单位为毫秒；权限拒绝时为 0。
}

// ScheduledPayload 保存任务及本次运行的计划时间。
type ScheduledPayload struct {
	JobID, RunID string
	ScheduledAt  time.Time
	TaskKey      string // 动态任务实例的 key；静态 job 为空串。
}

// BotOnlinePayload 保存上线实例的账号信息。
type BotOnlinePayload struct{ AdapterID, AdapterInstanceID, AccountID, AccountDisplayName string }

// CommandMenuReadyPayload 通知相关插件接管手动菜单；ChatID 为空表示整个实例就绪。
// ChatID uses type:chatID and is empty for account-level notifications.
type CommandMenuReadyPayload struct{ AdapterID, AdapterInstanceID, AccountID, ChatID string }

// payload 将命令菜单就绪载荷纳入 Payload 类型集合。
func (*CommandMenuReadyPayload) payload() {}

// OfflineReason 指定实例离线的原因。
type OfflineReason int

const (
	OfflineStopped        OfflineReason = iota + 1 // 主动停止。
	OfflineAdapterExited                           // Adapter 进程退出。
	OfflineInstanceFailed                          // 实例报告致命故障。
)

// BotOfflinePayload 保存离线原因及可选安全错误。
type BotOfflinePayload struct {
	AdapterID, AdapterInstanceID, AccountID string
	Reason                                  OfflineReason
	SafeError                               *errcode.Error
}

// AdapterEventPayload 保存 Adapter 扩展事件的版本及 JSON 原文。
type AdapterEventPayload struct {
	Version     uint32
	PayloadJSON string
}

// payload 将新消息载荷纳入 Payload 类型集合。
func (*CreatedPayload) payload() {}

// payload 将消息编辑载荷纳入 Payload 类型集合。
func (*EditedPayload) payload() {}

// payload 将消息删除载荷纳入 Payload 类型集合。
func (*DeletedPayload) payload() {}

// payload 将按钮点击载荷纳入 Payload 类型集合。
func (*ButtonClickedPayload) payload() {}

// payload 将成员变动载荷纳入 Payload 类型集合。
func (*MemberPayload) payload() {}

// payload 将回应新增载荷纳入 Payload 类型集合。
func (*ReactionAddedPayload) payload() {}

// payload 将命令调用载荷纳入 Payload 类型集合。
func (*CommandInvokedPayload) payload() {}

// payload 将定时触发载荷纳入 Payload 类型集合。
func (*ScheduledPayload) payload() {}

// payload 将机器人上线载荷纳入 Payload 类型集合。
func (*BotOnlinePayload) payload() {}

// payload 将机器人离线载荷纳入 Payload 类型集合。
func (*BotOfflinePayload) payload() {}

// payload 将 Adapter 自定义事件载荷纳入 Payload 类型集合。
func (*AdapterEventPayload) payload() {}
