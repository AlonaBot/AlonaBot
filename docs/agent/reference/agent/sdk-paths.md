# SDK 路径、Schema 与协议目标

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

## 服务目标与登记

`rpc.JSON` 与 `StreamJSON` 的 target 使用 `plugin_id/service_name`；服务端以 `/service_name` 声明本插件自有服务，身份由 Core 的认证 Session 决定。稳定 ID 必须非空并使最终服务名满足既有命名规则。

完整与流式模式分别登记目标；LLM 与 Run 的流式服务名追加 `.stream`。`p.RPCStream(stream)` 的 Handler 需要流式调用上下文。

## 父事件上下文

Service 调用通过 `InvocationContext` 继承父事件的 `actor`、`default_target` 和 `chat_type`（编号为 8）。Service Handler 通过 `c.User()`、`c.Session()` 和 `c.ChatType()` 读取这些字段。

没有真实入站事件时，`c.ChatType()` 返回 `message.ChatUnspecified`。

## Schema 标识与编码

JSON Schema ID 为包导入路径加 `.` 加类型名，版本默认是 1，由类型的 `SchemaVersion() uint32` 覆盖。例如 `github.com/AlonaBot/AlonaBot/sdk/agent.RunRequest`、`sdk/agent/hook.RequestInput`（后者也使用完整模块前缀）。

生成器追踪 `rpc.JSON`、`rpc.StreamJSON` 与 Agent 封装中的构造声明。`rpc.Proto` 沿用消息描述符和版本 1。`json.RawMessage` 表示原始 JSON，`time.Time` 编码为 RFC3339 字符串。工具输入要求 JSON 对象。

普通 Go 构建与 CLI 共用 Service、流式 Service 和工具的推导规则，保留精确整数端点和可空容器。按钮与事件总线沿用 JSON 编解码。

## 能力协商与调用错误

能力名 `service_discover`、`service_role_access`、`service_reentrant`、`service_stream` 的版本均为 1，使用 HELLO/HELLO_ACK 的 supported/required/intersection 精确协商。Core 与 SDK 均广告支持，Core 按调用方认证 Session 的实际交集检查发现与流式请求。

流式调用和发现缺能力返回 `Unsupported`；声明角色授权、重入或流式服务的插件在激活前同样明确返回 `Unsupported`。

普通 `agent.run` 与 Goal 调用沿用真实服务查找的错误，服务缺失为 `NotFound`；当前 Agent 角色不可用时保留原有 `Unavailable`。完整 `llm.Generate` 复用已存在的生成服务。

## 服务发现与协议字段

发现 Filter 的空 Schema ID 或零版本表示该字段不限，Descriptor 返回 Target、PluginID、RouteID、Priority、Encoding、InputSchemaID/Version、OutputSchemaID/Version、DeltaSchemaID/Version、Reentrant 与 Optional。

delta Schema 为空表示普通服务。

通用协议源：

- [service.proto](../../../../contracts/proto/alonabot/v1/service.proto)
- [route.proto](../../../../contracts/proto/alonabot/v1/route.proto)
- [invocation.proto](../../../../contracts/proto/alonabot/v1/invocation.proto)

### 服务与流式字段编号

ServiceSpec 使用 reentrant=7、delta_schema_id=8、delta_schema_version=9、optional=10（bool）；排序使用已有的 RouteDescriptor.priority。ServiceInvocation.stream_id=7 由 Core 绑定真实在途调用。

StreamCall 的 target/stream_id/encoding/schema_id/schema_version/payload 为 1～6。

StreamDelta 的 stream_id/sequence/encoding/schema_id/schema_version/payload 为 1～6。

父调用、Session、权限、期限、序号在 Core 边界复核；stream_id 是关联值，认证由 Session 与在途父调用提供。

## Run 步骤与事件

`RunStep.Kind` 为 `model` 或 `tool`，恰好设置 `Model *llm.Response` 或 `Tool *agent.ToolResult`。

ToolCall 的 Name 是完整目标，CallID 是 Provider 工具调用标识，Arguments 为完整 JSON 对象。ToolResult 的 Call 保留实际执行参数，Raw 保留原始 JSON 结果，Text 为模型可见文本，Failure 可选。Failure.Code 保存错误码，Message 保存完整原因。

RunEvent.Kind 为 `text_delta/tool_started/tool_finished`，分别使用 Text、Call、Result；Sequence 在整个 Run 内从零递增，RequestID 关联模型请求。RunStep 的顺序是实际执行顺序。

## 钩子输入与补丁

钩子输入统一携带 Meta。RunInput 的 Request 为初始 RunRequest；RequestInput 的 Request 为 RequestView；两者 Injections 都为当前有效列表。RequestView 包含 Persona、Messages、Model、MaxOutputTokens、Tools。

Message 的 Role 使用 hook.Role，常量为 RoleUser/RoleAssistant/RoleTool，ToolCalls 保存 assistant 调用，ToolResult 保存对应结果，Replay 为 Provider 私有只读 JSON。Tool 的 Name 为完整标识，Description 为工具说明，InputSchema 为 JSON Schema。

Injection 包含可信 PluginID/RouteID、Key、Scope、Text。

RequestPatch 的 Persona、Messages、Model、MaxOutputTokens、Tools 为指针；RunPatch.Request 也为指针；nil 保持值，指向空值允许显式清空。Replay 保持原样。输出 token 规则沿用 llm.Request。

## 钩子结果与观察者

ResponseInput/ResponseOutcome.Response 为实际模型响应，后者另含 Failure。RunOutcome.Result 为已确认 RunResult，另含 Failure。ToolCallInput.Call、ToolResultInput.Result 保留实际调用和结果。

ToolCallPatch.Arguments 的 nil 保持参数，非 nil 必须为有效 JSON 对象；ToolResultPatch.Text 和 ResponsePatch.Text 的 nil 保持文本，指向空串显式清空。观察者的公共服务输出为 `Observed {}`，SDK Handle 仍只返回 error。

## Goal 管理与评估

Goal 的 IDRequest.ID 为目标 ID；ListRequest 为空对象，ListResponse.Goals 返回创建者全部目标。Goal.RunCount 为 uint64，LatestEvaluation 可缺失；Reason 保存暂停或失败原因。

CheckerInput 包含 GoalID、Condition、Runs（按顺序的已保存 RunResult）；返回 Evaluation{Verdict,Reason}。CreateRequest.RecoveryPolicy 空值采用 Manual；Automatic 仅为已定义策略，Agent 尚未实现时应明确拒绝。

所有管理接口都须按可信创建者鉴权，未知 ID 返回 NotFound。操作错误进入 Paused，Impossible 进入 Failed，Met 进入 Completed，Cancel 进入 Cancelled。
