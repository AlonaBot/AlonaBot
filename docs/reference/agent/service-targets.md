# SDK 包与服务目标

本页列出 Agent 相关 SDK 入口对应的服务目标，面向按包名查找协议目标的组件作者与维护者。
更新时机：SDK 入口或固定服务名变化时。

目标格式、Schema 标识与能力协商见[服务调用与流式传输](../protocol/services.md)。

## 对照表

| SDK 包 | 入口 | 服务目标 |
| --- | --- | --- |
| `sdk/llm` | `Generate` | `@agent/llm.generate` |
| `sdk/llm` | `GenerateStream` | `@agent/llm.generate.stream` |
| `sdk/agent` | `Run` | `@agent/agent.run` |
| `sdk/agent` | `RunStream` | `@agent/agent.run.stream` |
| `sdk/agent/hook` | 在插件上用 `AgentHook` 和 `AgentObserver` 登记[各阶段](hooks.md#阶段接口) | 本插件 `agent.hook.<阶段小写>.<id>` 服务，route ID 为 `svc.` 加服务名 |
| `sdk/agent/goal` | `Create` | `@agent/goal.create` |
| `sdk/agent/goal` | `Get` | `@agent/goal.get` |
| `sdk/agent/goal` | `List` | `@agent/goal.list` |
| `sdk/agent/goal` | `Pause` | `@agent/goal.pause` |
| `sdk/agent/goal` | `Resume` | `@agent/goal.resume` |
| `sdk/agent/goal` | `Cancel` | `@agent/goal.cancel` |
| `sdk/agent/goal` | `p.AgentHook(goal.Checker, id)` | 本插件 `goal.checker.<id>` |
| `sdk/rpc` | `Discover` | `core.service.discover` |
| `sdk/rpc` | 流式初始调用 | `core.service.stream.call` |
| `sdk/rpc` | 提供方增量 | `core.service.stream.emit` |
| `sdk/rpc` | 接收方回调 | `sdk.service.stream.delta` |
| `sdk/tool` | `List` | `core.tool.list` |
| `sdk/tool` | `Invoke` | `core.tool.invoke` |
| `sdk/tool` | `Authorize`、`RequireConfirmation` | `core.tool.confirm` |
| `sdk/tool` | `SyncOperations` | `core.tool.sync_operations` |
| `sdk/tool` | `OperationPolicies` | `core.tool.operation_policies` |
