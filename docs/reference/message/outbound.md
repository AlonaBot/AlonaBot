# 出站消息

本页说明插件如何查询目标支持的消息格式、发送与编辑消息，Core 与 Adapter 的发送预检和出站协议字段，文本与 Markdown 的写法及出站渲染，以及物理回执与原始片段下标的关联规则，面向发送消息的插件作者、编写出站 Hook 的组件作者与实现消息能力和 Sender 的 Adapter 作者。
更新时机：格式描述、预检规则、发送入口、出站协议字段、文本片段、Markdown 渲染、BeforeSend 格式处理、回执结构或片段下标规则变化时。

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

## 包级发送与 Context 发送

`sdk/send` 提供 `Send`、`SendText`、`Edit`、`Delete`、`GetMessageFormats` 和 `Options`。`send` 包级函数发起独立调用，Context 同名方法关联 Handler 的 inbound、Trace、权限、取消和期限。发送接收可选的 `send.Options`，部分成功同时返回已有回执和错误。`GetMessageFormats(sid)` 返回目标的可发送格式、平台扩展和组合规则。

把实例写进会话 SID，直接发送并处理回执和错误。片段与 SID 的构造见[消息片段与会话 SID](model.md)，回复配置与默认目标见[回复](https://alonabot.github.io/docs/tutorial/messages#回复)与[回复配置](#回复配置)。

## 标准格式

`message.StandardFormats()` 定义 text、markdown、image、video、voice、file、mention、quote、forward、buttons 的字段 Schema 和完整 `send_message` 例子。

详情的标准 part 字段为 `text/entities`、`content`、`source/caption`（file 另带 `filename/mime`）、`user_id/display`、`message_ref`、`nodes`、`rows`；完整 Schema 与递归节点以 SDK 返回为准。

实体的偏移和长度以 UTF-16 码元计，实体类别沿用 SDK 的数值枚举。forward 节点选择自编 `parts` 或同目标、同实例的确认 `message_ref`；选项按钮只公开 `label`。

### 格式状态与媒体来源

描述 JSON 使用 snake_case。标准格式版本为 1；未声明的格式状态为 `unknown`，已声明的 `supported`/`unsupported` 保留。检查 `Capability.Name` 时使用 `message.SendCapability`。

缺少格式声明的 Adapter，发送能力的 `TextLimit` 仍返回到 text/markdown，状态保持 `unknown`。

`Sources` 使用 `https_url`、`media_ref`、`incoming`、`inline_base64`；Agent 将 `incoming` 显示为 `attachment`，并按管理员策略提供 `local_path`。

校验 `send_message` 的媒体来源字段时，可用 `message.SourceAttachment` 和 `message.SourceLocalPath` 匹配这两个名称。

`Sources` 缺省表示来源未知；`TextLimit`、`ButtonLabelLimit` 缺省表示未声明，存在时保留 SDK 的计量单位。同账号转发入站媒体时，Core 可为 Adapter 将来源解析为 `platform_file`。

## 扩展目录

扩展目录保留完整名称、版本、用途、载荷 Schema、载荷例子和 AdapterID。Agent 将载荷例子包装为 `{"parts":[{"type":"<name>","version":1,"payload":{...}}]}`。

校验 part 字段时，可使用 `message.PartFieldType`、`message.PartFieldVersion` 和 `message.PartFieldPayload`。组合说明列出规则名、涉及的格式和发送例子。平台通过 `Registry.WithCheck` 执行实际判定。

## 发送预检

预检复用发送的目标授权、结构、格式策略和扩展 Schema 检查。媒体 Store 核对来源 Session、期限与完整目标授权，以 Store 快照替换 MIME 及 Incoming 的大小、有效期和可读状态，保留来源类别和授权 token。已知不可读的 Incoming 在跨实例取件前拒绝，同实例平台文件复用保持可用。

平台预检收到 CoreToken 已清空的签发前按钮。缺少决定性元数据时返回 `unknown`，确定违规时返回 `unsupported`。预检保留状态和具体错误，全程只读。

### 最终链检查

发送和编辑在最后一次 BeforeSend 改写后检查最终链的实例格式及限额。发送还核对全部媒体来源。有按钮或需租约的媒体时，Core 在签发和租约前调用 Adapter 的只读检查。其他链由 SDK 冻结注册表在第一次平台发送前检查组合。

## 编辑正文

编辑正文须恰为一条 text 或一条已声明 extension，可附既有 buttons；文本编辑的原消息 ID、实例编辑能力与回复修饰条件保持原样。Core 完成资源门禁和准备后调用一次 `Editor.Edit`，平台返回的回执与错误同时保留。

### 流式回复

`c.Stream(next)` 按发送顺序返回 `[]message.StreamMessage`。即使返回错误，也应先处理已有条目。按消息遍历 `Results` 可依次取得首发和每次编辑的回执：

```go
messages, err := c.Stream(next)
for _, m := range messages {
    for _, result := range m.Results {
        recordReceipt(m.Ref, result)
    }
}
return err
```

每条消息的 `Text` 包含已生成的正文。编辑节流会合并增量，每次编辑提交完整前缀。只有 `SendAccepted` 更新 `Accepted`，取消同时到达时也保留该确认。最后一次请求返回 `SendUnknown` 时，`Unknown` 为真。例如首发「今天」成功，编辑为「今天下雨」的结果未知，`Accepted` 仍为「今天」。

平台未声明编辑能力时，SDK 缓冲到 `io.EOF` 后按文本限额分条发送，每条的 `Accepted` 为全文或空串。调用取消时，SDK 仍把回调已返回的增量填入当前消息，超出限额的部分按相同规则拆成后续条目。缓冲期间取消或回调报错时，全部缓冲正文也按此规则拆分。未发送的条目只含 `Text`，`Ref`、`Accepted` 和 `Results` 为空，`Unknown` 为假。

## 协议字段

消息定义见 [message.proto](../../../contracts/proto/alonabot/v1/message.proto)。

### 消息描述

`core.message.describe` 接收 `DescribeMessageRequest`，返回目标的消息格式、扩展与组合（`MessageDescription`），使用 protobuf schema version 1。`to` 缺省时按可信父目标补齐，目标与发送共用当前准入规则。

### Adapter 声明

Adapter 在 `AdapterDescriptor` 中声明支持的消息格式（`MessageFormat`）、格式组合（`MessageCombination`）与扩展（`ExtensionDeclaration`），字段见 [adapter.proto](../../../contracts/proto/alonabot/v1/adapter.proto) 与 [message.proto](../../../contracts/proto/alonabot/v1/message.proto)。

`SupportStatus` 区分 unknown（缺少声明或无法决定）、supported 与 unsupported。

正文实体和媒体说明实体共用同一条发送规则。Core 校验后将实体原样交给 Adapter，不单独协商说明实体能力。Adapter 无法保留格式时必须返回 `UNSUPPORTED`，禁止静默删除格式或链接。旧版 Adapter 可能忽略新增的 Protobuf 字段，使用富文本说明前请升级到已处理 `caption_entities` 的版本。

### 只读预检

`adapter.message.check` 复用 `AdapterSendRequest` 的实例、目标、消息链和代次，返回 CheckMessageResponse。SDK 注册表通过 `adapter.operations` 公布 `sdk/message.check`。Core 先核对目录、Session 与代次；在发送路径上，只有按钮或需租约的媒体触发此额外预检。

Store 只读补齐授权 MIME 并保留来源类别和 token，预检状态与错误可同时返回。

### 会话目标

`Target.chat_id` 保存 `类型:会话ID`，话题仍由 `thread_id` 承载。会话操作的请求指定 `adapter_instance_id`，Core 从该实例补齐平台和账号。

### 回复配置

`SendRequest.reply_config` 缺省关闭。回复、流式发送、自动回复、命令用法提示和命令拒绝提示显式设置该字段。Core 只在可信原消息的会话应用配置。显式修饰使用 `mention`、`quote`、`prefix` 和 `forward_threshold`；目标离开当前会话时，提及、引用和回复配置请求返回 INVALID_ARGUMENT。

## 文本格式与出站渲染

### 文本与 Markdown

普通文本用 `message.Text("原文")`，通用 Markdown 用 `message.Markdown("**原文**")`。已有富文本实体可继续通过 `message.TextSegment{Text: text, Entities: entities}` 发送。

四种媒体片段通过 `caption_entities` 标记[说明中的富文本](model.md#构造消息片段)。回复前缀只影响正文偏移。说明为空却带实体、范围越界、起止位置切断 UTF-16 代理对或缺少实体所需属性（如链接的 URL）时，Core 返回 `INVALID_ARGUMENT`。

Telegram MarkdownV2 等平台方言通过对应 Adapter 声明的 Action 发送，方言参数留在该 Action 的载荷中。

### BeforeSend 与富文本

普通 BeforeSend 接收已渲染的富文本及已加入的回复前缀。Core 每次收到 Hook 回包都会清除外部 `core_markdown`，仅为等值往返或唯一匹配的原文本恢复通用 Markdown 归属；正文改写后若仍需 Markdown 策略，Hook 返回显式 `message.Markdown(...)` 让 Core 重新渲染。

最终链的格式与限额检查见[发送预检](#最终链检查)。

### 出站渲染

Core 在出站 Hook 前统一渲染通用 Markdown 并应用回复前缀；`TextSegment.core_markdown` 保留原格式归属，发送和预检按 Markdown 策略核对实际文本。每次 Hook 回包先补齐引用目标，再清除外部标记并从可追溯原文恢复归属；目录 Schema 隐藏该内部字段。`AdapterSendRequest` 只携带实例、目标、链和代次。

Core 与 Adapter SDK 须配套构建。

### 文本片段协议

`TextSegment` 已删除的 `format` 字段在 [message.proto](../../../contracts/proto/alonabot/v1/message.proto) 中保留为 reserved。普通文本使用 `text`，富文本加上 `entities`，通用 Markdown 使用独立的 `Segment.markdown`。仍带该字段的二进制 Protobuf 消息链可以读取，该字段作为未知字段处理。

## 发送回执与片段关联

### 保留原始片段下标

需要将物理回执关联回原始 parts 时，交互发送用 `c.Send(content, send.Options{KeepSegmentIndexes: true, ReplyConfig: true})` 保留回复配置，定时发送用 `send.Send(ctx, sid, content, send.Options{KeepSegmentIndexes: true})`。

启用 `KeepSegmentIndexes` 后，Core 为交互与无父调用的包级发送都跟踪原始片段下标。Core 自动添加的引用、提及和独立前缀没有调用方来源；修改已有文本保留其来源，按阈值封装的 forward 关联全部被封装的原始片段。每项物理结果、状态和错误完整保留。AfterSend、调试观察与回复修饰记账继续接收实际发送链及其内部平台下标。

`SendRequest.keep_segment_indexes` 由 `send.Options.KeepSegmentIndexes` 设置。

#### BeforeSend 改链限制

Core 对每个 BeforeSend 回传先执行既有的无副作用归一化与校验，再立即比较消息链。

等值回传与无 Hook 路径保留原下标映射；首次非等值改链（包括仅改 caption）返回 FAILED_PRECONDITION：`rich receipt attribution unavailable after BeforeSend rewrite`，在按钮签发、媒体租约和平台投递前终止，并返回 REJECTED 回执。

多个 Hook 中首个改链即拒绝，后续恢复原内容的 Hook 不再执行。普通 Send、SendTo、SendText 和 Stream 保持现有调用前提和 Hook 改链行为；需要原始 parts 回执的富消息发送须显式传入此选项。

### 发送模式与优先顺序

同一逻辑消息只使用一种发送路径：`SendPlanner.SendPlan`、`ChainSender.SendChain`、单段 Sender，按此顺序选择。整链或计划失败不会退回下一路径重发。整链和计划通过 `Registry.Support` 声明支持的标准格式，单段发送仍按实例方法推导支持情况。

计划的每项 `SendOperation` 包含原始顶层下标和执行回调。所有下标须恰好归属于一项计划操作，计划创建只能校验和分组；读取媒体、展开平台引用及写入平台属于相应的执行回调。SDK 依序执行，在失败或取消后标记未尝试项。媒体可以通过 `Context.OpenMedia` 或 `adapter.OpenMedia` 按当前操作的上下文分块读取。

### 整链发送与片段下标

`ChainSender` 自行填写 `SendResult.PartResults`，`SegmentIndexes` 指向本次收到的链的零基顶层下标；一项物理操作消费整链时列出全部下标，拆分发送按实际操作分组。Core 用主消息 ID 对应的 accepted 部件确认哪些回复前缀与提及已投递，再为后续 Edit 恢复修饰。

严格原片段回执也只重映射 Adapter 已提供的下标。只返回顶层 ID 或省略相关片段明细时，整体回执仍保留，相应回复编辑修饰与原片段关联缺失。独立 Sender 的顶层片段映射由 SDK 分发补齐。

### 逻辑发送与物理回执

一次逻辑发送使用 `adapter.NewReceipt(to)`。每次物理操作执行后 `Add(part)` 自动分配连续的 PartIndex，并复制 SegmentIndexes 和 PlatformMessageIDs 作为记录时的快照；调用方可复用输入缓冲，Error 对象、ID 不可用标记及其他字段保留原有语义。

若失败导致执行中止，以剩余操作的片段下标分组调用 `MarkNotAttempted(groups...)`。

### 回执汇总

`Result(acceptedAt, capabilitiesUsed)` 保留全部操作回执：全部接受为 accepted，部分接受为 partial，无接受且存在未知为 unknown，其余为 rejected。

逻辑发送结果按首次出现顺序去重已接受消息 ID，以第一个为主 ID；对同一消息的 markup 更新仍保留独立物理回执，相册 ID 顺序保持不变，并同时返回首个操作错误。

独立 Sender 返回 partial 和已确认 ID、缺少物理明细时，以 unknown 部件保留这些 ID、原错及片段归属；逻辑结果保留 Sender 的主 ID，后续片段为 not_attempted。每次物理发送前检查取消或到期，已取得的回执完整保留。
