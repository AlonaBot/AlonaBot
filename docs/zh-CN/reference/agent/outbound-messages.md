# 按目标查询与预检出站消息

交互回合使用当前 Handler 查询目标，随后沿同一 Context 发送；定时任务使用已保存的会话和实例，通过根级函数查询及发送。所有查询都执行当前的会话与发信准入；Context 方法保留可信父调用、Actor 和原目标回复许可。

```go
description, err := c.DescribeMessage(c.Session(), sdk.Via(c.Instance()))
if err != nil {
    return err
}
// description.Formats、Extensions 和 Combinations 供本轮工具描述与格式查询使用。
status, err := c.CheckMessage(c.Session(), content, sdk.Via(c.Instance()))
if err != nil {
    return err
}
if status == message.SupportUnsupported {
    return errcode.Unsupported.New("message is unsupported")
}
_, err = c.Send(content)
return err
```

根级签名为 `sdk.DescribeMessage(ctx, to, opts...) (*message.OutboundDescription, error)` 和 `sdk.CheckMessage(ctx, to, content, opts...) (message.SupportStatus, error)`，`opts` 使用现有 `sdk.Via(instanceID)`。`to` 使用会话 SID；实例单独由 Via 指定。根级入口沿用 `sdk.Send` 的独立调用许可，交互回复使用 Context 方法。

`message.StandardFormats()` 定义 text、markdown、image、video、voice、file、mention、quote、forward、buttons 的字段 Schema 和完整 `send_message` 例子。详情的标准 part 字段为 `text/entities`、`content`、`source/caption`（file 另带 `filename/mime`）、`user_id/display`、`message_ref`、`nodes`、`rows`；完整 Schema 与递归节点以 SDK 返回为准。实体的偏移和长度以 UTF-16 码元计，实体类别沿用 SDK 的数值枚举。forward 节点选择自编 `parts` 或同目标、同实例的确认 `message_ref`；选项按钮只公开 `label`。

描述 JSON 使用 snake_case。标准格式版本为 1；未声明的格式状态为 `unknown`，已声明的 `supported`/`unsupported` 保留。即使旧 Adapter 缺少格式声明，实例原有 `message.send.TextLimit` 仍返回到 text/markdown，状态保持 unknown。`Sources` 使用 `https_url`、`media_ref`、`incoming`、`inline_base64`；Agent 将 incoming 显示为 attachment，并按管理员策略提供 local_path。`Sources` 缺省表示来源未知；`TextLimit`、`ButtonLabelLimit` 缺省表示未声明，存在时保留 SDK 的计量单位。 同账号转发入站媒体时，Core 可为 Adapter 将来源解析为 `platform_file`。

扩展目录保留完整名称、版本、用途、载荷 Schema、载荷例子和 AdapterID。Agent 将载荷例子包装为 `{"parts":[{"type":"<name>","version":1,"payload":{...}}]}`。组合说明列出规则名、涉及的格式和发送例子。平台通过 `Registry.WithCheck` 执行实际判定。

预检复用发送的目标授权、结构、格式策略和扩展 Schema 检查。媒体 Store 核对来源 Session、期限与完整目标授权，只读补齐可信 MIME，保留原来源类别和 token。平台预检收到签发前的按钮。缺少决定性元数据时返回 `unknown`，确定违规时返回 `unsupported`。预检保留状态和具体错误，全程只读。

发送在最后一次 BeforeSend 改写后检查最终链和全部媒体来源。链有按钮或需租约的媒体时，Core 在签发和租约前调用 Adapter 的只读预检；纯文本沿用一次平台发送 RPC。

需要将物理回执关联回原始 parts 时，交互发送调用 `c.Send(content, sdk.RequireOriginalSegmentIndexes())` 或 `c.SendTo(to, content, sdk.Via(instance), sdk.RequireOriginalSegmentIndexes())`，定时发送调用 `sdk.Send(ctx, to, content, sdk.Via(instance), sdk.RequireOriginalSegmentIndexes())`。选项只适用于发送；DescribeMessage、CheckMessage、ReadNodes 和平台动作只接受 Via，传入该选项返回 INVALID_ARGUMENT。

启用 `RequireOriginalSegmentIndexes` 后，Core 为交互与无父调用的根级发送都跟踪原始片段下标。Core 自动添加的引用、提及和独立前缀没有调用方来源；修改已有文本保留其来源，按阈值封装的 forward 关联全部被封装的原始片段。每项物理结果、状态和错误完整保留。AfterSend、调试观察与回复修饰记账继续接收实际发送链及其内部平台下标。

Core 对每个 BeforeSend 回传先执行既有的无副作用归一化与校验，再立即比较消息链。等值回传与无 Hook 路径保留原下标映射；首次非等值改链（包括仅改 caption）返回 FAILED_PRECONDITION：`rich receipt attribution unavailable after BeforeSend rewrite`，在按钮签发、媒体租约和平台投递前终止，并返回 REJECTED 回执。多个 Hook 中首个改链即拒绝，后续恢复原内容的 Hook 不再执行。普通 Send、SendTo、SendText 和 Stream 保持现有调用前提和 Hook 改链行为；需要原始 parts 回执的富消息发送须显式传入此选项。

读取需要用户确认的本地文件前，调用 `tool.ConfirmRequired(ctx, operation, summary, effect)`，完整展示路径与目标。它在策略 allow 时仍运行现有确认流程，deny 优先拒绝；缺少可信交互 Actor 时失败。摘要沿用 1024 字节上限，超长摘要返回错误。`tool.Confirm` 保持按现有策略决定是否确认。

## 在共享包定义平台功能

插件与 Adapter 可共同引用同一份类型化定义，名称和版本集中维护：

```go
var Face = message.DefineExtension[FacePayload]("sample.face", 1)
var Poke = sdk.DefineAdapterEvent[PokePayload]("sample.poke", 1)
var SetMute = action.Define[MuteParams, MuteResult]("sample.set_mute", 1, action.ScopeChat)
var Mute = sdk.DefinePermission("sample.mute").Implies(sdk.ChatAdmin)

// 插件发送、订阅与调用均引用定义。
content := Face.Segment(FacePayload{ID: 1})
subscription := Poke.Subscription()
result, err := SetMute.Call(c, to, MuteParams{}, sdk.Via(instance))
```

扩展通过 `Key` 返回名称与版本，通过 `Describe` 补充类型化示例，`Descriptor` 返回载荷 Schema 与元数据，`Decode` 核对片段身份后读取载荷。标准格式可通过 `message.StandardText.Key()` 等常量获取版本身份。事件定义通过 `Registry.Events` 注册，`New(base, payload)` 构造事件，`Decode` 按名称和版本读取载荷。权限定义通过 `LabelKey` 设置文案键、`Declaration` 导出声明、`Permission` 和 `Names` 提供插件权限检查入口。

动作定义提供 `Declaration`、`EncodeParams`、`DecodeParams`、`EncodeResult` 与 `DecodeResult`。范围使用 `action.ScopeChat` 或 `action.ScopeAccount`。`Call` 同时返回 `Result.Value`、完整 `Result.Raw` 与安全错误；解码失败仍保留 Raw。`CallRaw` 原样返回结果。`action.Value` 构造类型化结果，`action.FromRaw` 保留原文并解码；Adapter 分发以非空 Raw 为优先。

## 原生扩展资源

扩展格式与扩展事件可直接包含 `message.MediaSource`、`ReferenceSegment`、`ButtonsSegment` 和 `Chain`。Schema 推导在这些类型的节点写入 `x-alonabot-resource`，例如 `{"type":"media","version":1}`；数组、map 和指针保留原有形状，可空资源的 `null` 原样保留。Core 与 SDK 共用该定义 Schema 的编译、精确数值校验和资源定位。

```go
type MediaCard struct {
    Title string              `json:"title"`
    Image message.MediaSource `json:"image"`
}
var ImageCard = message.DefineExtension[MediaCard]("sample.image_card", 1)
var MediaReceived = sdk.DefineAdapterEvent[MediaCard]("sample.media_received", 1)
```

插件通过 `ImageCard.Segment(card)` 发送；从实例扩展目录取得 `message.MessageFormat` 后，也可调用 `message.FromFormat(format, rawJSON)` 构造相同的片段。`rawJSON` 使用 `json.Marshal(card)` 得到的原生字段，媒体来源沿用 `MediaRef`、`Incoming`、`MIME` 等字段名。Chain 的 JSON 为带 `type` 和 `value` 的片段数组，例如 `[{"type":"text","value":{"Text":"hello","Format":0,"Entities":null}}]`。`message.StandardFormats()` 继续提供 Agent 工具使用的既有形状和来源选项。

资源定位只沿 `properties`、`items`、`additionalProperties` 和本地 `$ref` 到资源节点，节点内部由对应资源模型处理。资源外的 `oneOf`、`anyOf`、`allOf` 在注册边界拒绝；chain 内的片段联合及嵌套扩展由链处理流程解释。定义形状变化须增加版本。

Send、Edit 与 CheckMessage 都按目标实例的冻结定义处理资源。每次 BeforeSend 返回后及最终副作用前，Core 补齐引用、校验结构和格式/来源策略，授权全部媒体并提供可信 MIME，必要时执行只读组合预检。实际发送与编辑才签发按钮和准备媒体租约；失败或取消释放已取得租约。Adapter 收到同一原生 JSON 中的已准备来源和按钮 token。公开 Sources 描述调用者可用来源；Core 为本次操作解析出的 `platform_file` 保留其既有授权。

编辑正文须恰为一条 text 或一条已声明 extension，可附既有 buttons；文本编辑的原消息 ID、实例编辑能力与回复修饰条件保持原样。Core 完成资源门禁和准备后调用一次 `Editor.Edit`，平台返回的回执与错误同时保留。

协议版本为 **2.0**。升级时需配套构建 Core、插件、Adapter、Agent 和 WebUI；旧主版本在认证后收到 `FAILED_PRECONDITION: protocol major version mismatch`。Protobuf 包路径 `alonabot/v1` 和既有载荷 `schemaVersion=1` 保留。

## 注册 Adapter 实现

```go
func (*platform) Registry() *adapter.Registry[*instance] {
    return adapter.NewRegistry[*instance]("sample").
        Messages(adapter.Handle(Face, (*instance).SendFace)).
        Actions(adapter.HandleAction(SetMute, (*instance).SetMute)).
        Events(Poke).
        Permissions(Mute).
        Support(message.StandardImage.Key(), adapter.FormatPolicy{
            Sources: []message.MediaSourceName{message.SourceHTTPSURL},
        })
}
```

`Adapter[I].Start` 返回具体账号实例 `I`。`Instance` 提供 `Account` 与 `Stop`，可按实际能力实现 `TextSender`、`MentionSender`、各媒体 Sender 和 `ForwardSender`。独立片段默认按顺序分发；`ChainSender` 接管整条链，并用 `Receipt` 保存每次物理操作的片段下标。Markdown 通过 `Support` 启用并依赖 `TextSender`；引用和按钮也通过 `Support` 启用且须有 `ChainSender`。用 `WithCombinations` 发布编排说明，用 `WithCheck` 执行只读组合检查，用 `WithCapabilities` 发布平台额外能力。内置能力须和方法集及版本 1 一致。文本与 Markdown 的显式限额分别生效，Markdown 通过原格式门禁后再渲染为带实体的文本。HTTP 路由由可选的 `HTTPProvider.HTTP()` 提供。

`sdk.RunAdapter` 每次启动创建一个冻结快照，在握手前调用 `Descriptor.Validate()` 汇总定义错误。同一 Session 的注册声明、动作发现和分发读取同一快照。扩展载荷通过冻结 Schema 校验后，才解码为 Go 类型并交给平台实现。重启后采用本次启动时的注册表。编译期入口 `New()` 返回实现 `adapter.Adapter[I]` 的对象。

Adapter 可用 `adapter.MessageCreated`、`MessageEdited`、`MessageDeleted`、`MemberJoined`、`MemberLeft`、`ReactionAdded`、`ButtonClicked` 从基础事件和标准载荷构造事件；基础事件提供来源、会话及关联消息等字段。

一次逻辑发送使用 `adapter.NewReceipt(to, instanceID)`。每次物理操作执行后 `Add(part)` 自动分配连续的 PartIndex，保留 SegmentIndexes、全部平台 ID、ID 不可用标记与错误；首次失败后，以剩余操作的片段下标分组调用 `MarkNotAttempted(groups...)`。`Result(acceptedAt, capabilitiesUsed)` 保留全部操作回执：全部接受为 accepted，部分接受为 partial，无接受且存在未知为 unknown，其余为 rejected；首个已接受消息 ID 为主 ID，首个操作错误与结果同时返回。
