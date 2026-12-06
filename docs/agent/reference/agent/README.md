# Agent、服务与生命周期 API

消息匹配与分发顺序见[事件、消息与路由](../../concepts/events-routing.md)，生命周期回调见[SDK 休眠回调](../management/hibernation.md#sdk-休眠回调)。

## 本目录

- [可用状态](status.md)：各项 Agent 接口的实现状态
- [Generate 与 Run](generate-run.md)：llm.Generate 与 agent.Run 的请求与模式
- [AI 钩子、提示词与响应修改](hooks.md)：AI 钩子、提示词注入与响应修改
- [Core 通用接口与传输规范](service-protocol.md)：服务发现、流式调用等 Core 通用接口
- [Goal 管理与恢复](goals.md)：Goal 的创建、管理与恢复
- [SDK 路径、Schema 与协议目标](sdk-paths.md)：SDK 包路径、Schema 与服务目标格式
- [注入、跨块改写和手动恢复示例](hook-examples.md)：注入、跨块改写与手动恢复示例
- [读取入站引用](inbound-references.md)：读取入站消息引用的原消息
- [按目标查询与预检出站消息](outbound-messages.md)：按目标查询与预检出站消息
- [SDK 具名取值](named-values.md)：SDK 固定取值字段的具名枚举
