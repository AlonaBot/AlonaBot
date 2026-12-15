# 按目标查询与预检出站消息

交互回合用当前 Handler 的 Context 查询目标并发送。定时任务使用已保存的 SID，通过包级入口独立查询或发送。两种查询都沿用发送权限。Context 方法保留可信父调用、Actor 和原目标回复许可。

```go
description, err := c.GetMessageFormats(c.Session())
if err != nil {
    return err
}
// description.Formats、Extensions 和 Combinations 可供本轮工具描述使用。
_, err = c.Send(content, send.Options{ReplyConfig: true})
return err
```

包级格式查询用 `send.GetMessageFormats(ctx, sid)`。发送的格式和组合检查由 Core 与 Adapter 的冻结注册表执行。检查拒绝时读取发送返回的错误及已有回执。

## 构造消息片段

消息构造函数直接返回具体片段。`message.ImageURL(url)` 可直接设置 `Caption` 等字段。片段仍可直接传给接受 `message.Content` 的发送方法，或放入 `message.Chain`。

给 `part` 赋不同类型的片段时，声明为 `var part message.Segment = message.Text(text)`。接收 `media.Image`、`media.Video`、`media.File` 的结果时先检查 `err`，出错时片段为对应类型的零值。

## 标准格式

`message.StandardFormats()` 定义 text、markdown、image、video、voice、file、mention、quote、forward、buttons 的字段 Schema 和完整 `send_message` 例子。

详情的标准 part 字段为 `text/entities`、`content`、`source/caption`（file 另带 `filename/mime`）、`user_id/display`、`message_ref`、`nodes`、`rows`；完整 Schema 与递归节点以 SDK 返回为准。

实体的偏移和长度以 UTF-16 码元计，实体类别沿用 SDK 的数值枚举。forward 节点选择自编 `parts` 或同目标、同实例的确认 `message_ref`；选项按钮只公开 `label`。

### 格式状态与媒体来源

描述 JSON 使用 snake_case。标准格式版本为 1；未声明的格式状态为 `unknown`，已声明的 `supported`/`unsupported` 保留。检查 `Capability.Name` 时使用 `message.SendCapability`。

即使旧 Adapter 缺少格式声明，发送能力的 `TextLimit` 仍返回到 text/markdown，状态保持 `unknown`。

`Sources` 使用 `https_url`、`media_ref`、`incoming`、`inline_base64`；Agent 将 `incoming` 显示为 `attachment`，并按管理员策略提供 `local_path`。

校验 `send_message` 的媒体来源字段时，可用 `message.SourceAttachment` 和 `message.SourceLocalPath` 匹配这两个名称。

`Sources` 缺省表示来源未知；`TextLimit`、`ButtonLabelLimit` 缺省表示未声明，存在时保留 SDK 的计量单位。同账号转发入站媒体时，Core 可为 Adapter 将来源解析为 `platform_file`。

## 扩展目录

扩展目录保留完整名称、版本、用途、载荷 Schema、载荷例子和 AdapterID。Agent 将载荷例子包装为 `{"parts":[{"type":"<name>","version":1,"payload":{...}}]}`。

校验 part 字段时，可使用 `message.PartFieldType`、`message.PartFieldVersion` 和 `message.PartFieldPayload`。组合说明列出规则名、涉及的格式和发送例子。平台通过 `Registry.WithCheck` 执行实际判定。

## 发送预检

预检复用发送的目标授权、结构、格式策略和扩展 Schema 检查。媒体 Store 核对来源 Session、期限与完整目标授权，以 Store 快照替换 MIME 及 Incoming 的大小、有效期和可读状态，保留原来源类别和授权 token。已知不可读的 Incoming 在跨实例取件前拒绝，同实例平台文件复用保持可用。

平台预检收到 CoreToken 已清空的签发前按钮。缺少决定性元数据时返回 `unknown`，确定违规时返回 `unsupported`。预检保留状态和具体错误，全程只读。

## BeforeSend 与富文本

普通 BeforeSend 接收已渲染的富文本及已加入的回复前缀。Core 每次收到 Hook 回包都会清除外部 `core_markdown`，仅为等值往返或唯一匹配的原文本恢复通用 Markdown 归属；正文改写后若仍需 Markdown 策略，Hook 返回显式 `message.Markdown(...)` 让 Core 重新渲染。

发送和编辑在最后一次 BeforeSend 改写后检查最终链的实例格式及限额。发送还核对全部媒体来源。有按钮或需租约的媒体时，Core 在签发和租约前调用 Adapter 的只读检查。其他链由 SDK 冻结注册表在第一次平台发送前检查组合。

### 文本与 Markdown

普通文本用 `message.Text("原文")`，通用 Markdown 用 `message.Markdown("**原文**")`。已有富文本实体可继续通过 `message.TextSegment{Text: text, Entities: entities}` 发送。

Telegram MarkdownV2 等平台方言通过对应 Adapter 声明的 Action 发送，方言参数留在该 Action 的载荷中。

## 原始片段与物理回执

需要将物理回执关联回原始 parts 时，交互发送用 `c.Send(content, send.Options{KeepSegmentIndexes: true, ReplyConfig: true})` 保留回复配置，定时发送用 `send.Send(ctx, sid, content, send.Options{KeepSegmentIndexes: true})`。

启用 `KeepSegmentIndexes` 后，Core 为交互与无父调用的包级发送都跟踪原始片段下标。Core 自动添加的引用、提及和独立前缀没有调用方来源；修改已有文本保留其来源，按阈值封装的 forward 关联全部被封装的原始片段。每项物理结果、状态和错误完整保留。AfterSend、调试观察与回复修饰记账继续接收实际发送链及其内部平台下标。

### BeforeSend 改链限制

Core 对每个 BeforeSend 回传先执行既有的无副作用归一化与校验，再立即比较消息链。

等值回传与无 Hook 路径保留原下标映射；首次非等值改链（包括仅改 caption）返回 FAILED_PRECONDITION：`rich receipt attribution unavailable after BeforeSend rewrite`，在按钮签发、媒体租约和平台投递前终止，并返回 REJECTED 回执。

多个 Hook 中首个改链即拒绝，后续恢复原内容的 Hook 不再执行。普通 Send、SendTo、SendText 和 Stream 保持现有调用前提和 Hook 改链行为；需要原始 parts 回执的富消息发送须显式传入此选项。

## 本地文件确认

读取需要用户确认的本地文件前，调用 `tool.RequireConfirmation(ctx, operation, summary, effect)`，完整展示路径与目标。它在策略 allow 时仍运行现有确认流程，deny 优先拒绝；缺少可信交互 Actor 时失败。摘要沿用 1024 字节上限，超长摘要返回错误。`tool.Authorize` 保持按现有策略决定是否确认。

## 在共享包定义平台功能

插件与 Adapter 可共同引用同一份类型化定义，名称和版本集中维护：

```go
package sampleapi

import (
	"github.com/AlonaBot/AlonaBot/sdk/event"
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
var Face = message.ExtensionFormat[FacePayload]("sample.face", 1).
	Describe("Platform face by ID", FacePayload{ID: 1})

// Poke 绑定共享互动事件。
var Poke = event.Event[PokePayload]("sample.poke", 1)

// SetMute 绑定会话范围的禁言动作。
var SetMute = action.Action[MuteParams, MuteResult]("sample.set_mute", 1, action.ScopeChat)

// Mute 声明平台禁言权限及其隐含权限。
var Mute = permission.Platform("sample.mute").Implies(permission.ChatAdmin)
```

### 绑定共享定义

Adapter 在 `Registry[I]` 中绑定共享定义与 `Instance` 的实现方法，说明、示例和 Schema 随同身份冻结注册。下例的 `platform` 实现 `adapter.Adapter[*Instance]`，`Instance` 实现账号生命周期及以下方法：

- `SendFace(context.Context, string, sampleapi.FacePayload) (*message.SendResult, *errcode.Error)`
- `SetMute(context.Context, string, sampleapi.MuteParams) (*adapter.ActionResult[sampleapi.MuteResult], *errcode.Error)`

```go
package sampleadapter

import (
	"example.com/sample/sampleapi"
	"github.com/AlonaBot/AlonaBot/sdk/adapter"
)

// Registry 将同一份共享定义绑定到账号实例的方法。
func (*platform) Registry() *adapter.Registry[*Instance] {
	return adapter.NewRegistry[*Instance]("sample").
		Messages(adapter.Handle(sampleapi.Face, (*Instance).SendFace)).
		Events(sampleapi.Poke).
		Actions(adapter.HandleAction(sampleapi.SetMute, (*Instance).SetMute)).
		Permissions(sampleapi.Mute)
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

### 扩展描述与示例快照

扩展通过 `Key` 返回名称与版本，通过 `Describe` 立即编码并保存类型化示例的 JSON 快照与原始错误，`Descriptor` 返回载荷 Schema、元数据及独立的示例字节，`Decode` 核对片段身份后读取载荷。示例中 slice、map、pointer 的后续修改，以及对返回示例字节的修改，都保持定义中的快照不变；再次调用 `Describe` 会替换该副本的快照与错误。

标准格式可通过 `message.StandardText.Key()` 等常量获取版本身份。

### 事件与权限定义

事件定义通过 `Declaration` 注册、`New(base, payload)` 构造、`Decode` 按名称及版本解码。权限定义通过 `LabelKey` 设置文案键、`Declaration` 导出声明、`Permission` 和 `Names` 提供插件权限检查入口。

### 动作定义

动作定义提供 `Declaration`、`EncodeParams`、`DecodeParams` 和 `EncodeResult`。范围使用 `action.ScopeChat` 或 `action.ScopeAccount`。

`Call` 保留完整的 `Result.Raw` 和调用返回的安全错误，解码后的值存入 `Result.Value`；解码失败时仍返回原文，并附带解码错误。`action.Value` 构造类型化结果。

通过 `adapter.HandleAction` 绑定的方法返回 `adapter.ActionResult`；有平台 JSON 时填 `Raw`，其余情况填 `Value` 由绑定入口编码。

## 原生扩展资源

扩展格式与扩展事件可直接包含 `message.MediaSource`、`ReferenceSegment`、`ButtonsSegment` 和 `Chain`。

Schema 推导在这些类型的节点写入 `x-alonabot-resource`，例如 `{"type":"media","version":1}`；数组、map 和指针保留原有形状，可空资源的 `null` 原样保留。Core 与 SDK 共用该定义 Schema 的编译、精确数值校验和资源定位。

```go
type MediaCard struct {
    Title string              `json:"title"`
    Image message.MediaSource `json:"image"`
}
var ImageCard = message.ExtensionFormat[MediaCard]("sample.image_card", 1)
var MediaReceived = event.Event[MediaCard]("sample.media_received", 1)
```

插件通过 `ImageCard.Segment(card)` 发送。编码后的载荷使用 `MediaCard` 的原生 JSON 字段，媒体来源沿用 `MediaRef`、`Incoming`、`MIME` 等字段名。

Chain 的 JSON 为带 `type` 和 `value` 的片段数组，例如 `[{"type":"text","value":{"Text":"hello","Format":0,"Entities":null}}]`。`message.StandardFormats()` 继续提供 Agent 工具使用的既有形状和来源选项。

### 资源定位

资源定位沿 `properties`、`items`、`prefixItems`、`additionalProperties` 和指向本地 JSON Pointer 的 `$ref` 到资源节点，节点内部由对应资源模型处理。同一载荷位置的同类资源声明合并后只交接一次，冲突声明在编译期报告具体位置。

注册拒绝同一载荷位置的静态引用环；锚点引用、动态引用和嵌套 Schema ID 的定位限制只作用于资源及通往资源的路径，普通分支继续使用共享解析器认可的引用语法与动态作用域。资源外的 `oneOf`、`anyOf`、`allOf` 在注册边界拒绝；chain 内的片段联合及嵌套扩展由链处理流程解释。定义形状变化须增加版本。

### 发送与编辑前的检查

发送、编辑及 Adapter 的只读组合检查按目标实例的冻结定义处理资源。每次 BeforeSend 返回后及最终副作用前，Core 补齐引用、校验结构和格式/来源策略，授权全部媒体并提供可信 MIME，必要时执行只读组合预检。实际发送与编辑才签发按钮和准备媒体租约；失败或取消释放已取得租约。

Adapter 收到同一原生 JSON 中的已准备来源和按钮 token。公开 Sources 描述调用者可用来源；Core 为本次操作解析出的 `platform_file` 保留其既有授权。

### 编辑正文

编辑正文须恰为一条 text 或一条已声明 extension，可附既有 buttons；文本编辑的原消息 ID、实例编辑能力与回复修饰条件保持原样。Core 完成资源门禁和准备后调用一次 `Editor.Edit`，平台返回的回执与错误同时保留。

### 协议版本

协议版本为 **2.0**。需配套构建 Core、插件、Adapter、Agent 和 WebUI；旧主版本在认证后收到 `FAILED_PRECONDITION: protocol major version mismatch`。Protobuf 包路径 `alonabot/v1` 和既有载荷 `schemaVersion=1` 保留。

## 注册 Adapter 实现

`Adapter[I].Registry()` 返回 `Registry[I]`，`Start` 返回该实例类型。实例可实现标准 Sender；`ChainSender` 接管整链。

Markdown 通过 `Support(message.StandardMarkdown.Key(), policy)` 显式启用并依赖 `TextSender`；引用和按钮还要求 `ChainSender`。`Support` 只接受版本 1 的标准格式键，未知名称或版本在冻结时报告。

组合说明与只读判定分别使用 `WithCombinations` 和 `WithCheck`；Adapter 实现 `adapter.HTTPRegistrar` 后，每次 Session 启动时可在 `RegisterHTTP(routes web.Registrar)` 中用 `routes.HTTP(method, path).Handle(handler)` 登记包级 HTTP 路由。

### 接口与命令能力

`I` 可为接口，冻结采用其静态方法集。`CommandSynchronizer` 与 `CommandMenuController` 共用 `commands.sync` 能力名称；操作目录、菜单配置及直接 RPC 分别按对应接口的冻结资格准入。

### 整链发送与片段下标

`ChainSender` 自行填写 `SendResult.PartResults`，`SegmentIndexes` 指向本次收到的链的零基顶层下标；一项物理操作消费整链时列出全部下标，拆分发送按实际操作分组。Core 用主消息 ID 对应的 accepted 部件确认哪些回复前缀与提及已投递，再为后续 Edit 恢复修饰。

严格原片段回执也只重映射 Adapter 已提供的下标。只返回顶层 ID 或省略相关片段明细时，整体回执仍保留，相应回复编辑修饰与原片段关联缺失。独立 Sender 的顶层片段映射由 SDK 分发补齐。

### 声明冻结与注册错误

每个 Session 在运行锁和业务准备前冻结一份声明与分发表，并通过 `Descriptor.Validate()` 汇总错误。注册、操作发现和分发共用此快照；生产账号的额外动态方法保持冻结能力不变。共享扩展通过 `adapter.Handle` 登记并绑定 Sender。

声明失败时仅完成认证握手，随后通过现有 `SESSION_ERROR` 报告 REGISTER 阶段及类型化错误码；重复事件按名称判重，重复扩展和动作按名称及版本判重，分类保留为 `ALREADY_EXISTS`。

Adapter 本地保留完整聚合原因，Core 接收安全消息 `invalid adapter descriptor`；该路径先于运行锁、配置准备、HTTP 监听、配置快照及 PREPARED 结束。扩展、事件和动作的载荷 Schema 在资源节点之外禁止使用 `oneOf`、`anyOf` 和 `allOf`。

### 入站事件

Adapter 可用 `adapter.MessageCreated`、`MessageEdited`、`MessageDeleted`、`MemberJoined`、`MemberLeft`、`ReactionAdded`、`ButtonClicked` 从基础事件和标准载荷构造事件；基础事件提供来源、会话及关联消息等字段。

### 逻辑发送与物理回执

一次逻辑发送使用 `adapter.NewReceipt(to)`。每次物理操作执行后 `Add(part)` 自动分配连续的 PartIndex，并复制 SegmentIndexes 和 PlatformMessageIDs 作为记录时的快照；调用方可复用输入缓冲，Error 对象、ID 不可用标记及其他字段保留原有语义。

若失败导致执行中止，以剩余操作的片段下标分组调用 `MarkNotAttempted(groups...)`。

### 回执汇总

`Result(acceptedAt, capabilitiesUsed)` 保留全部操作回执：全部接受为 accepted，部分接受为 partial，无接受且存在未知为 unknown，其余为 rejected。

逻辑发送结果按首次出现顺序去重已接受消息 ID，以第一个为主 ID；对同一消息的 markup 更新仍保留独立物理回执，相册 ID 顺序保持不变，并同时返回首个操作错误。

独立 Sender 返回 partial 和已确认 ID、缺少物理明细时，以 unknown 部件保留这些 ID、原错及片段归属；逻辑结果保留 Sender 的主 ID，后续片段为 not_attempted。每次物理发送前检查取消或到期，已取得的回执完整保留。
