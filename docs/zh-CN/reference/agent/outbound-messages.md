# 按目标查询与预检出站消息

交互回合使用当前 Handler 查询目标，随后沿同一 Context 发送；定时任务使用已保存的会话和实例，通过包级函数查询及发送。所有查询都执行当前的会话与发信准入；Context 方法保留可信父调用、Actor 和原目标回复许可。

```go
description, err := c.DescribeMessage(c.Session(), send.Via(c.Instance()))
if err != nil {
    return err
}
// description.Formats、Extensions 和 Combinations 供本轮工具描述与格式查询使用。
status, err := c.CheckMessage(c.Session(), content, send.Via(c.Instance()))
if err != nil {
    return err
}
if status == message.SupportUnsupported {
    return errcode.Unsupported.New("message is unsupported")
}
_, err = c.Send(content)
return err
```

包级签名为 `send.DescribeMessage(ctx, to, opts...) (*message.OutboundDescription, error)` 和 `send.CheckMessage(ctx, to, content, opts...) (message.SupportStatus, error)`，`opts` 使用现有 `send.Via(instanceID)`。`to` 使用会话 SID；实例单独由 Via 指定。包级入口沿用 `send.Send` 的独立调用许可，交互回复使用 Context 方法。

`message.StandardFormats()` 定义 text、markdown、image、video、voice、file、mention、quote、forward、buttons 的字段 Schema 和完整 `send_message` 例子。详情的标准 part 字段为 `text/entities`、`content`、`source/caption`（file 另带 `filename/mime`）、`user_id/display`、`message_ref`、`nodes`、`rows`；完整 Schema 与递归节点以 SDK 返回为准。实体的偏移和长度以 UTF-16 码元计，实体类别沿用 SDK 的数值枚举。forward 节点选择自编 `parts` 或同目标、同实例的确认 `message_ref`；选项按钮只公开 `label`。

描述 JSON 使用 snake_case。标准格式版本为 1；未声明的格式状态为 `unknown`，已声明的 `supported`/`unsupported` 保留。即使旧 Adapter 缺少格式声明，实例原有 `message.send.TextLimit` 仍返回到 text/markdown，状态保持 unknown。`Sources` 使用 `https_url`、`media_ref`、`incoming`、`inline_base64`、`platform_file`；Agent 将 incoming 显示为 attachment，并按管理员策略提供 local_path。`Sources` 缺省表示来源未知；`TextLimit`、`ButtonLabelLimit` 缺省表示未声明，存在时保留 SDK 的计量单位。

扩展目录保留声明的完整名称、版本、用途、载荷 Schema、载荷例子和 AdapterID；Agent 将载荷例子包装为 `{"parts":[{"type":"<name>","version":1,"payload":{...}}]}`。组合规则包含名称、涉及格式、说明和完整发送例子，平台的实际判定由 Adapter 的可选接口执行。

```go
// sdk/adapter
func Extension[T any](name string, version uint32) ExtensionDeclaration
func ExtensionFrom[T any](definition message.ExtensionDefinition[T]) ExtensionDeclaration
func (d ExtensionDeclaration) Describe(description string, example any) ExtensionDeclaration

type MessageChecker interface {
    CheckMessage(ctx context.Context, to string, chain message.Chain) (message.SupportStatus, *errcode.Error)
}
```

Adapter 在 `Descriptor.Formats` 和 `Descriptor.Combinations` 声明当前规则；扩展例子在 REGISTER 边界按同一载荷 Schema 校验。旧 `Extension[T](name, version)` 可继续注册。Core 按当前实例所属 Session 与代次读取描述，只为实现 MessageChecker 的实例公布 `sdk/message.check`。

预检先执行与发送一致的目标准入、基础结构与扩展 Schema 检查，再从媒体 Store 查询授权元数据。插件提交的 `MediaSource.MIME` 仍被拒绝；Store 核对 Session、期限与完整目标 Grant 后，读取已上传或已登记的 MIME，保留原 MediaRef/Incoming 和 token。预检不打开媒体文件、取件、执行出站 Hook、签发按钮、创建租约或发送平台请求。Checker 接收尚未签发 CoreToken 的按钮。缺少决定组合的元数据或缺少可选接口时返回 unknown；确定违反规则时返回 unsupported 及具体错误，权限、取消、目录和 RPC 错误完整返回。最终 Send 继续执行其完整校验与副作用链。

需要将物理回执关联回原始 parts 时，交互发送调用 `c.Send(content, send.RequireOriginalSegmentIndexes())` 或 `c.SendTo(to, content, send.Via(instance), send.RequireOriginalSegmentIndexes())`，定时发送调用 `send.Send(ctx, to, content, send.Via(instance), send.RequireOriginalSegmentIndexes())`。选项只适用于发送；DescribeMessage、CheckMessage、ReadNodes 和平台动作只接受 Via，传入该选项返回 INVALID_ARGUMENT。

启用 `RequireOriginalSegmentIndexes` 后，Core 为交互与无父调用的包级发送都跟踪原始片段下标。Core 自动添加的引用、提及和独立前缀没有调用方来源；修改已有文本保留其来源，按阈值封装的 forward 关联全部被封装的原始片段。每项物理结果、状态和错误完整保留。AfterSend、调试观察与回复修饰记账继续接收实际发送链及其内部平台下标。

Core 对每个 BeforeSend 回传先执行既有的无副作用归一化与校验，再立即比较消息链。等值回传与无 Hook 路径保留原下标映射；首次非等值改链（包括仅改 caption）返回 FAILED_PRECONDITION：`rich receipt attribution unavailable after BeforeSend rewrite`，在按钮签发、媒体租约和平台投递前终止，并返回 REJECTED 回执。多个 Hook 中首个改链即拒绝，后续恢复原内容的 Hook 不再执行。普通 Send、SendTo、SendText 和 Stream 保持现有调用前提和 Hook 改链行为；需要原始 parts 回执的富消息发送须显式传入此选项。

读取需要用户确认的本地文件前，调用 `tool.ConfirmRequired(ctx, operation, summary, effect)`，完整展示路径与目标。它在策略 allow 时仍运行现有确认流程，deny 优先拒绝；缺少可信交互 Actor 时失败。摘要沿用 1024 字节上限，超长摘要返回错误。`tool.Confirm` 保持按现有策略决定是否确认。

## 在共享包定义平台功能

插件与 Adapter 可共同引用同一份类型化定义，名称和版本集中维护：

```go
package sampleapi

import (
	"github.com/AlonaBot/AlonaBot/sdk"
	"github.com/AlonaBot/AlonaBot/sdk/action"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	"github.com/AlonaBot/AlonaBot/sdk/permission"
)

// FacePayload 保存平台表情标识。
type FacePayload struct {
	ID int `json:"id"`
}

// PokePayload 保存被互动的平台用户。
type PokePayload struct {
	UserID string `json:"user_id"`
}

// MuteParams 指定平台用户及禁言状态。
type MuteParams struct {
	UserID string `json:"user_id"`
	Muted  bool   `json:"muted"`
}

// MuteResult 保存平台返回的禁言状态。
type MuteResult struct {
	Muted bool `json:"muted"`
}

// Face 绑定共享表情格式及其展示示例。
var Face = message.DefineExtension[FacePayload]("sample.face", 1).
	Describe("Platform face by ID", FacePayload{ID: 1})

// Poke 绑定共享互动事件。
var Poke = sdk.DefineAdapterEvent[PokePayload]("sample.poke", 1)

// SetMute 绑定会话范围的禁言动作。
var SetMute = action.Define[MuteParams, MuteResult]("sample.set_mute", 1, action.ScopeChat)

// Mute 声明平台禁言权限及其隐含权限。
var Mute = sdk.DefinePermission("sample.mute").Implies(permission.ChatAdmin)
```

Adapter 直接把共享定义投影到 `Descriptor.Extensions`，说明、示例和 Schema 随同身份一起注册：

```go
package sampleadapter

import (
	"example.com/sample/sampleapi"
	"github.com/AlonaBot/AlonaBot/sdk/adapter"
)

// descriptor 返回该平台的共享声明。
func descriptor() *adapter.Descriptor {
	return &adapter.Descriptor{
		AdapterID:   "sample",
		Extensions:  []adapter.ExtensionDeclaration{adapter.ExtensionFrom(sampleapi.Face)},
		Events:      []adapter.EventDeclaration{sampleapi.Poke.Declaration()},
		Actions:     []adapter.ActionDeclaration{sampleapi.SetMute.Declaration()},
		Permissions: []adapter.PermissionDeclaration{sampleapi.Mute.Declaration()},
	}
}
```

插件发送引用同一个 `sampleapi.Face`：

```go
package sampleplugin

import (
	"example.com/sample/sampleapi"
	"github.com/AlonaBot/AlonaBot/sdk"
)

// sendFace 使用与 Adapter 注册相同的扩展定义发送。
func sendFace(c *sdk.EventContext) error {
	_, err := c.Send(sampleapi.Face.Segment(sampleapi.FacePayload{ID: 1}))
	return err
}
```

扩展通过 `Key` 返回名称与版本，通过 `Describe` 立即编码并保存类型化示例的 JSON 快照与原始错误，`Descriptor` 返回载荷 Schema、元数据及独立的示例字节，`Decode` 核对片段身份后读取载荷。示例中 slice、map、pointer 的后续修改，以及对返回示例字节的修改，都保持定义中的快照不变；再次调用 `Describe` 会替换该副本的快照与错误。标准格式可通过 `message.StandardText.Key()` 等常量获取版本身份。事件定义通过 `Declaration` 注册、`New(base, payload)` 构造、`Decode` 按名称及版本解码。权限定义通过 `LabelKey` 设置文案键、`Declaration` 导出声明、`Permission` 和 `Names` 提供插件权限检查入口。

动作定义提供 `Declaration`、`EncodeParams`、`DecodeParams`、`EncodeResult` 与 `DecodeResult`。范围使用 `action.ScopeChat` 或 `action.ScopeAccount`。`Call` 保留完整的 `Result.Raw` 和调用返回的安全错误，解码后的值存入 `Result.Value`；解码失败时仍返回原文，并附带解码错误。`CallRaw` 原样返回 JSON 和调用错误。`action.Value` 构造类型化结果，`action.FromRaw` 保留原文并解码。实现 `adapter.ActionExecutor` 时，有平台 JSON 就直接返回原文，否则用 `EncodeResult` 编码类型化结果。

当前运行入口继续使用 `Descriptor` 及现有实例接口。升级共享定义时，将事件、动作和权限的 `Declaration()` 填入对应字段，插件改用上述定义方法；扩展通过 `adapter.ExtensionFrom(sharedDefinition)` 注册，直接复用共享定义的名称、版本、Schema、说明、示例与原始错误；原 `adapter.Extension[T](name, version)` 继续可用。`RunAdapter` 在业务准备前调用 `Descriptor.Validate()`，汇总重复、名称归属、Schema 与示例错误。声明失败时仅完成认证握手，随后通过现有 `SESSION_ERROR` 报告 REGISTER 阶段及类型化错误码；重复事件按名称判重，重复扩展和动作按名称及版本判重，分类保留为 `ALREADY_EXISTS`。Adapter 本地保留完整聚合原因，Core 接收安全消息 `invalid adapter descriptor`；该路径先于运行锁、配置准备、HTTP 监听、配置快照及 PREPARED 结束。扩展、事件和动作的载荷 Schema 在资源节点之外禁止使用 `oneOf`、`anyOf` 和 `allOf`。

Adapter 可用 `adapter.MessageCreated`、`MessageEdited`、`MessageDeleted`、`MemberJoined`、`MemberLeft`、`ReactionAdded`、`ButtonClicked` 从基础事件和标准载荷构造事件；基础事件提供来源、会话及关联消息等字段。

一次逻辑发送使用 `adapter.NewReceipt(to, instanceID)`。每次物理操作执行后 `Add(part)` 自动分配连续的 PartIndex，并复制 SegmentIndexes 和 PlatformMessageIDs 作为记录时的快照；调用方可复用输入缓冲，Error 对象、ID 不可用标记及其他字段保留原有语义；若失败导致执行中止，以剩余操作的片段下标分组调用 `MarkNotAttempted(groups...)`。`Result(acceptedAt, capabilitiesUsed)` 保留全部操作回执：全部接受为 accepted，部分接受为 partial，无接受且存在未知为 unknown，其余为 rejected。逻辑发送结果按首次出现顺序去重已接受消息 ID，以第一个为主 ID；对同一消息的 markup 更新仍保留独立物理回执，相册 ID 顺序保持不变，并同时返回首个操作错误。
