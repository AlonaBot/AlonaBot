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
