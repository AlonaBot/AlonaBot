# 未发布

### Added

- 插件可在 `llm.Generate`、`agent.Run` 及其流式调用中附带媒体。SDK 自动向当前 `@agent` 授予读取权限，媒体处理需要配套 Agent 支持。
- 插件可注册 `BeforeCompact` 追加摘要保留重点，或用 `AfterCompact` 观察已发布的压缩结果。派发由配套 Agent 实现。
