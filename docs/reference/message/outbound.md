# 出站消息

本页说明出站消息的格式目录、发送与编辑预检、出站协议、Markdown 渲染，以及回执与原始片段下标的关联规则，面向维护消息链路、SDK 与 Adapter 契约的贡献者。
更新时机：格式描述、预检规则、出站协议字段、Markdown 渲染、BeforeSend 格式处理、回执结构或片段下标规则变化时。

插件如何查询格式、发送、编辑和流式输出见文档站的[消息进阶](https://alonabot.github.io/docs/advanced/messaging)，Adapter 如何实现发送接口与声明格式见[消息发送与格式声明](https://alonabot.github.io/docs/develop/adapter-messaging)。

格式查询与发送使用相同的目标准入规则。`sdk/send` 的包级函数发起独立调用。Handler 的 Context 方法则关联入站事件，保留可信父调用、Actor、权限、取消与期限。

## 标准格式

`message.StandardFormats()` 定义 text、markdown、image、video、voice、file、mention、quote、forward、buttons 的字段 Schema 和完整 `send_message` 例子。

详情的标准 part 字段为 `text/entities`、`content`、`source/caption`（file 另带 `filename/mime`）、`user_id/display`、`message_ref`、`nodes`、`rows`；完整 Schema 与递归节点以 SDK 返回为准。

实体的偏移和长度以 UTF-16 码元计，实体类别沿用 SDK 的数值枚举。forward 节点选择自编 `parts` 或同目标、同实例的确认 `message_ref`；选项按钮只公开 `label`。

### 格式状态与媒体来源

描述 JSON 使用 snake_case。标准格式版本为 1；没有声明的格式状态为 `unknown`。

缺少格式声明的 Adapter，发送能力的 `TextLimit` 仍返回到 text/markdown，状态保持 `unknown`。

`Sources` 使用 `https_url`、`media_ref`、`incoming`、`inline_base64`；Agent 将 `incoming` 显示为 `attachment`，并按管理员策略提供 `local_path`。

`Sources` 缺省表示来源未知；`TextLimit`、`ButtonLabelLimit` 缺省表示未声明，存在时保留 SDK 的计量单位。同账号转发入站媒体时，Core 可为 Adapter 将来源解析为 `platform_file`。

## 扩展目录

扩展目录保留完整名称、版本、用途、载荷 Schema、载荷例子和 AdapterID。Agent 把载荷例子包装为 `{"parts":[{"type":"<name>","version":1,"payload":{...}}]}`。

组合说明列出规则名、涉及的格式和发送例子，实际判定由 Adapter 登记的检查方法执行。

## 发送预检

预检复用发送的目标授权、结构、格式策略和扩展 Schema 检查。媒体 Store 核对来源 Session、期限与完整目标授权，以 Store 快照替换 MIME 及 Incoming 的大小、有效期和可读状态，保留来源类别和授权 token。已知不可读的 Incoming 在跨实例取件前拒绝，同实例平台文件复用保持可用。

平台预检收到 CoreToken 已清空的签发前按钮。缺少决定性元数据时返回 `unknown`，确定违规时返回 `unsupported`。预检保留状态和具体错误，全程只读。

### 最终链检查

发送和编辑在最后一次 BeforeSend 改写后检查最终链的实例格式及限额。发送还核对全部媒体来源。有按钮或需租约的媒体时，Core 在签发和租约前调用 Adapter 的只读检查。其他链由 SDK 冻结注册表在第一次平台发送前检查组合。

## 编辑正文

编辑正文须恰为一条 text 或一条已声明的 extension，可以附带既有 buttons。Core 完成资源检查和准备后，只调用一次 `Editor.Edit`，平台返回的回执与错误同时保留。

### 流式回复

SDK 在 `Stream` 中把增量合并为若干次发送和编辑，每次编辑提交完整前缀。

- **确认范围**：只有平台明确接受的请求更新 `Accepted`。例如首发「今天」成功，编辑为「今天下雨」的结果未知，`Accepted` 仍为「今天」，`Unknown` 为真。
- **不能编辑的平台**：SDK 缓冲到 `io.EOF`，再按文本限额分条发送。
- **取消或回调报错**：已经返回的增量仍按限额拆分并写入结果。没有发送的条目只含 `Text`。

## 协议字段

消息定义见 [message.proto](../../../contracts/proto/alonabot/v1/message.proto)。

### 消息描述

`core.message.describe` 接收 `DescribeMessageRequest`，返回目标的消息格式、扩展与组合（`MessageDescription`），使用 protobuf schema version 1。`to` 缺省时按可信父目标补齐，目标与发送共用当前准入规则。

### Adapter 声明

Adapter 在 `AdapterDescriptor` 中声明支持的消息格式（`MessageFormat`）、格式组合（`MessageCombination`）与扩展（`ExtensionDeclaration`），字段见 [adapter.proto](../../../contracts/proto/alonabot/v1/adapter.proto) 与 [message.proto](../../../contracts/proto/alonabot/v1/message.proto)。

`SupportStatus` 区分 unknown（缺少声明或无法决定）、supported 与 unsupported。

### 只读预检

`adapter.message.check` 复用 `AdapterSendRequest` 的实例、目标、消息链和代次，返回 CheckMessageResponse。SDK 注册表通过 `adapter.operations` 公布 `sdk/message.check`。Core 先核对目录、Session 与代次；在发送路径上，只有按钮或需租约的媒体触发此额外预检。

Store 只读补齐授权 MIME 并保留来源类别和 token，预检状态与错误可同时返回。

### 会话目标

`Target.chat_id` 保存 `类型:会话ID`，话题仍由 `thread_id` 承载。会话操作的请求指定 `adapter_instance_id`，Core 从该实例补齐平台和账号。

### 回复配置

| 选项 | 作用 |
| --- | --- |
| `ReplyConfig` | 请求平台的长消息转发阈值。命令的首条反馈（包括用法和拒绝提示）还会自动加上提及、引用和前缀 |
| `ForwardConfig` | 只请求转发阈值，不影响后续命令反馈的首条修饰。`Stream` 的每段首次发送都使用它 |

两个选项缺省关闭，都要求可信的原会话。显式的正数 `ForwardThreshold` 优先。正文超过阈值且平台支持时才合并转发。旧版 Core 忽略 `forward_config`，应先升级 Core。

普通事件、Raw 订阅和派生服务调用不会自动添加修饰，只保留显式的消息段与发送选项。

## 文本格式与出站渲染

### 出站渲染

Core 在出站 Hook 之前统一渲染通用 Markdown，并应用回复前缀。

| 目标实例 | 处理 |
| --- | --- |
| 支持 `message.markdown` | 核对格式策略后渲染为富文本，用 `TextSegment.core_markdown` 标记来源。图片和原始 HTML 返回 `UNSUPPORTED` |
| 不支持 `message.markdown` | 降级为纯文本片段，再按 `text` 策略核对 |

`core_markdown` 是内部字段，不出现在目录 Schema 中。Telegram MarkdownV2 等平台方言不经过这一步，由对应 Adapter 声明的动作发送。

### BeforeSend 与富文本

BeforeSend 接收已渲染的富文本，以及已加入的回复前缀。每次 Hook 返回后，Core 依次处理：

1. 补齐引用目标。
2. 清除外部传入的 `core_markdown`。
3. 内容没有变化，或能唯一匹配到原文本时，恢复 Markdown 标记。

Hook 改写正文后仍需要 Markdown 策略时，应返回 `message.Markdown(...)`，由 Core 重新渲染。最终链的检查见[发送预检](#最终链检查)。

### 文本片段协议

普通文本使用 `text`，富文本加上 `entities`，通用 Markdown 使用独立的 `Segment.markdown`。

`TextSegment` 已删除的 `format` 字段在 [message.proto](../../../contracts/proto/alonabot/v1/message.proto) 中保留为 reserved。仍带该字段的二进制消息链可以读取，该字段作为未知字段处理。

## 发送回执与片段关联

### 保留原始片段下标

`send.Options.KeepSegmentIndexes` 设置 `SendRequest.keep_segment_indexes`，要求 Core 把物理回执关联回调用方的原始片段。

| 内容 | 关联的原始片段 |
| --- | --- |
| Core 自动添加的引用、提及和独立前缀 | 无 |
| 被 Core 修改的文本 | 原来的片段 |
| 按阈值合并的转发 | 被合并的全部片段 |

AfterSend、调试观察与回复修饰记账仍使用实际发送链和其中的下标。

#### BeforeSend 改链限制

Core 对每个 BeforeSend 回传先执行既有的无副作用归一化与校验，再立即比较消息链。

等值回传与无 Hook 路径保留原下标映射；首次非等值改链（包括仅改 caption）返回 FAILED_PRECONDITION：`rich receipt attribution unavailable after BeforeSend rewrite`，在按钮签发、媒体租约和平台投递前终止，并返回 REJECTED 回执。

多个 Hook 中首个改链即拒绝，后续恢复原内容的 Hook 不再执行。没有启用该选项的发送不受此限制。

### 发送模式与优先顺序

同一逻辑消息只使用一种发送路径：`SendPlanner.SendPlan`、`ChainSender.SendChain`、单段 Sender，按此顺序选择。整链或计划失败不会退回下一路径重发。整链和计划通过 `Registry.Support` 声明支持的标准格式，单段发送仍按实例方法推导支持情况。

计划的每项 `SendOperation` 包含原始顶层下标和执行回调。所有下标须恰好归属于一项计划操作，计划创建只能校验和分组；读取媒体、展开平台引用及写入平台属于相应的执行回调。SDK 依序执行，在失败或取消后标记未尝试项。

### 整链发送与片段下标

`ChainSender` 自行填写 `SendResult.PartResults`，`SegmentIndexes` 指向本次收到的链的零基顶层下标；一项物理操作消费整链时列出全部下标，拆分发送按实际操作分组。Core 用主消息 ID 对应的 accepted 部件确认哪些回复前缀与提及已投递，再为后续 Edit 恢复修饰。

严格原片段回执也只重映射 Adapter 已提供的下标。只返回顶层 ID 或省略相关片段明细时，整体回执仍保留，相应回复编辑修饰与原片段关联缺失。独立 Sender 的顶层片段映射由 SDK 分发补齐。

### 回执汇总

一次逻辑发送的结果保留全部物理操作的回执，状态按以下规则汇总：

| 物理操作 | 汇总状态 |
| --- | --- |
| 全部接受 | accepted |
| 部分接受 | partial |
| 没有接受，且有未知 | unknown |
| 其余 | rejected |

逻辑发送结果按首次出现顺序去重已接受消息 ID，以第一个为主 ID；对同一消息的 markup 更新仍保留独立物理回执，相册 ID 顺序保持不变，并同时返回首个操作错误。

独立 Sender 返回 partial 和已确认 ID、缺少物理明细时，以 unknown 部件保留这些 ID、原错及片段归属；逻辑结果保留 Sender 的主 ID，后续片段为 not_attempted。每次物理发送前检查取消或到期，已取得的回执完整保留。
