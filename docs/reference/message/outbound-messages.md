# 按目标查询与预检出站消息

本页说明插件如何查询目标支持的消息格式、发送与编辑消息，以及 Core 与 Adapter 的发送预检和相关协议字段，面向发送消息的插件作者与实现消息能力的 Adapter 作者。
更新时机：格式描述、预检规则、发送入口或出站协议字段变化时。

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

把实例写进会话 SID，直接发送并处理回执和错误。片段与 SID 的构造见[消息片段与会话 SID](message-model.md)，回复配置与默认目标见[按回调选择 Context](../sdk/callback-contexts.md#默认目标与回复配置)。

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

## 协议字段

消息定义见 [message.proto](../../../contracts/proto/alonabot/v1/message.proto)。

### 消息描述

`core.message.describe` 接收 `DescribeMessageRequest{to=1}`，返回 `MessageDescription{formats=1, extensions=2, combinations=3}`，使用 protobuf schema version 1。`to` 缺省时按可信父目标补齐，目标与发送共用当前准入规则。

### Adapter 声明

`AdapterDescriptor` 包含 message_formats=7、message_combinations=8；`ExtensionDeclaration` 包含 description=4、example_json=5。

`MessageFormat` 字段顺序为 name、version、status、description、schema_json、example_json、sources、text_limit、button_label_limit、adapter_id（编号 1～10）。

`MessageCombination` 为 name=1、formats=2、description=3、example_json=4。

SupportStatus 的 0/1/2 分别表示 unknown/supported/unsupported。

### 只读预检

`adapter.message.check` 复用 `AdapterSendRequest` 的实例、目标、消息链和代次，返回 CheckMessageResponse。SDK 注册表通过 `adapter.operations` 公布 `sdk/message.check`。Core 先核对目录、Session 与代次；在发送路径上，只有按钮或需租约的媒体触发此额外预检。

Store 只读补齐授权 MIME 并保留来源类别和 token，预检状态与错误可同时返回。

### 会话目标

`Target.chat_id` 保存 `类型:会话ID`，话题仍由 `thread_id` 承载。会话操作的请求指定 `adapter_instance_id`，Core 从该实例补齐平台和账号。

### 回复配置

`SendRequest.reply_config=4` 缺省关闭。回复、流式发送、自动回复和命令用法提示显式设置该字段。Core 只在可信原消息的会话应用配置。显式修饰使用 `mention=5`、`quote=6`、`prefix=7` 和 `forward_threshold=8`；目标离开当前会话时，提及、引用和回复配置请求返回 INVALID_ARGUMENT。
