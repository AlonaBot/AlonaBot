# 文本格式与出站渲染

本页说明普通文本、富文本与通用 Markdown 的写法，以及 Core 在 BeforeSend 前后的 Markdown 渲染与格式归属，面向发送文本的插件作者和编写出站 Hook 的组件作者。
更新时机：文本片段、Markdown 渲染或 BeforeSend 格式处理变化时。

## 文本与 Markdown

普通文本用 `message.Text("原文")`，通用 Markdown 用 `message.Markdown("**原文**")`。已有富文本实体可继续通过 `message.TextSegment{Text: text, Entities: entities}` 发送。

Telegram MarkdownV2 等平台方言通过对应 Adapter 声明的 Action 发送，方言参数留在该 Action 的载荷中。

## BeforeSend 与富文本

普通 BeforeSend 接收已渲染的富文本及已加入的回复前缀。Core 每次收到 Hook 回包都会清除外部 `core_markdown`，仅为等值往返或唯一匹配的原文本恢复通用 Markdown 归属；正文改写后若仍需 Markdown 策略，Hook 返回显式 `message.Markdown(...)` 让 Core 重新渲染。

最终链的格式与限额检查见[发送预检](outbound-messages.md#最终链检查)。

## 出站渲染

Core 在出站 Hook 前统一渲染通用 Markdown 并应用回复前缀；`TextSegment.core_markdown` 保留原格式归属，发送和预检按 Markdown 策略核对实际文本。每次 Hook 回包先补齐引用目标，再清除外部标记并从可追溯原文恢复归属；目录 Schema 隐藏该内部字段。`AdapterSendRequest` 只携带实例、目标、链和代次。

Core 与 Adapter SDK 须配套构建。

## 文本片段协议

`TextSegment` 已删除的 `format` 字段在 [message.proto](../../../contracts/proto/alonabot/v1/message.proto) 中保留为 reserved。普通文本使用 `text`，富文本加上 `entities`，通用 Markdown 使用独立的 `Segment.markdown`。仍带该字段的二进制 Protobuf 消息链可以读取，该字段作为未知字段处理。
