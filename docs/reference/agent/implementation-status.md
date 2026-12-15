# 可用状态

本页说明 SDK 与 Agent/Core 实现方共用的公开契约当前实现到什么程度，面向判断某项 Agent 能力能否直接使用的组件作者。
更新时机：交付项的实现程度或能力协商变化时。

四类 Builder、OnSleep、llm.Generate 已提供 SDK 实现。Agent 工具循环、钩子调度、注入、改写及 Goal 执行由 Agent 服务实现；Core 运行时已支持服务发现、重入、角色授权与增量路由，通过对应能力协商启用。

## 交付项

按可用性分两组交付：

| 交付项 | 当前版本完成程度 |
|---|---|
| 四类 matcher builder | 完成 SDK 实现及调用方调整，见[匹配器](../sdk/matchers.md) |
| `OnSleep` | 完成 SDK 实现，消费已有 `STOPPING(IDLE)`，见[生命周期回调](../sdk/lifecycle.md#休眠回调) |
| `llm.Generate` | 完成命名及调用接口调整，复用现有生成服务 |
| `agent.Run`、AI 钩子、流式接口、Goal | 定义完整接口、数据契约及 SDK 调用／注册入口 |
| 服务发现、角色授权、回调重入、流式传输 | Core 运行时已支持，按会话协商四项能力 @1 |

## 未支持的能力

依赖尚未实现的能力时，沿用 capability 协商返回明确的未支持错误；Agent 服务尚未注册时保留 `NotFound`。文档分别标注“契约已定义”和“运行时已支持”。
