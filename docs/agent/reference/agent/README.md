# Agent、服务与生命周期 API

本目录说明 Agent 组件、Core 服务调用与生命周期回调的公开契约，面向编写插件、Agent 和 Adapter 的组件作者。
更新时机：新增或改变 Agent、服务、钩子与 Goal 的公开接口时。

| 页面 | 内容 |
| --- | --- |
| [`implementation-status.md`](implementation-status.md) | 各项 Agent 接口的实现状态 |
| [`generate-run.md`](generate-run.md) | llm.Generate 与 agent.Run 的请求与模式 |
| [`hooks.md`](hooks.md) | AI 钩子、提示词注入与响应修改 |
| [`hook-examples.md`](hook-examples.md) | 注入、跨块改写与手动恢复示例 |
| [`service-protocol.md`](service-protocol.md) | 服务发现、流式调用等 Core 通用接口 |
| [`goals.md`](goals.md) | Goal 的创建、管理与恢复 |
| [`sdk-paths.md`](sdk-paths.md) | SDK 包路径、Schema 与服务目标格式 |
| [`inbound-references.md`](inbound-references.md) | 读取入站消息引用的原消息 |
| [`outbound-messages.md`](outbound-messages.md) | 按目标查询与预检出站消息 |
| [`named-values.md`](named-values.md) | SDK 固定取值字段的具名枚举 |
