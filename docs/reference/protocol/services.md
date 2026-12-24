# 服务调用与流式传输

本页说明 Core 通用服务调用、服务发现、受控重入、流式传输及相关能力协商与协议字段，面向声明、提供或调用 RPC 服务的组件作者与维护者。
更新时机：服务目标格式、Schema 规则、能力名或服务相关协议字段变化时。

Core 已实现下列通用运行时，通过认证 Session 的能力交集检查发现与流式请求。各 SDK 入口对应的服务目标见[SDK 包与服务目标](../agent/README.md#sdk-包与服务目标)。

## 普通方法

使用 `rpc.JSON[In, Out](target)` 或 `rpc.Proto[In, Out](target)` 声明普通方法，提供方通过 `owner.RPC(method).Handle(handler)` 登记，调用方通过 `method.Call(ctx, in)` 获取结果。

Handler 接收 `*sdk.RPCContext`，直接传入 `c` 可继承当前父调用，关联在 Handler 返回时撤销。普通方法与流式方法都可同时返回有效结果和业务错误。

回调签名：

- 普通 RPC：`func(*sdk.RPCContext, In) (Out, error)`
- 流式 RPC：`func(*sdk.RPCContext, In, func(Delta) error) (Out, error)`

RPC Handler 可读取继承的可信用户与会话。将结果返回调用方，由调用方回复消息或执行平台动作：

```go
p.RPC(rpc.JSON[Note, Note]("/echo")).Handle(
    func(c *sdk.RPCContext, note Note) (Note, error) {
        slog.Info("echo requested", "caller", c.Caller())
        return note, nil
    })
```

## 服务目标与登记

`rpc.JSON` 与 `StreamJSON` 的 target 使用 `plugin_id/service_name`；服务端以 `/service_name` 声明本插件自有服务，身份由 Core 的认证 Session 决定。稳定 ID 必须非空并使最终服务名满足既有命名规则。

完整与流式模式分别登记目标；LLM 与 Run 的流式服务名追加 `.stream`。`p.RPCStream(stream)` 的 Handler 需要流式调用上下文。

## 父事件上下文

Service 调用通过 `InvocationContext` 继承父事件的 `actor`、`default_target` 和 `chat_type`（编号为 8）。Service Handler 通过 `c.User()`、`c.Session()` 和 `c.ChatType()` 读取这些字段。没有真实入站事件时，`chat_type` 为 `UNSPECIFIED`。

没有真实入站事件时，`c.ChatType()` 返回 `message.ChatUnspecified`。

## Schema 标识与编码

JSON Schema ID 为包导入路径加 `.` 加类型名，版本默认是 1，由类型的 `SchemaVersion() uint32` 覆盖。例如 `github.com/AlonaBot/AlonaBot/sdk/agent.RunRequest`、`sdk/agent/hook.RequestInput`（后者也使用完整模块前缀）。

生成器追踪 `rpc.JSON`、`rpc.StreamJSON` 与 Agent 封装中的构造声明。`rpc.Proto` 沿用消息描述符和版本 1。`json.RawMessage` 表示原始 JSON，`time.Time` 编码为 RFC3339 字符串。工具输入要求 JSON 对象。

普通 Go 构建与 CLI 共用 Service、流式 Service 和工具的推导规则，保留精确整数端点和可空容器。按钮与事件总线沿用 JSON 编解码。

## 服务发现

```text
rpc.Discover(ctx, rpc.Filter{InputSchemaID: inputID})
```

`Filter` 按输入／输出 Schema ID 及版本筛选，空 Schema ID 或零版本表示该字段不限。

`Descriptor` 返回 Target、PluginID、RouteID、Priority、Encoding、InputSchemaID/Version、OutputSchemaID/Version、DeltaSchemaID/Version、Reentrant 与 Optional。delta Schema 为空表示普通服务。

`RouteDescriptor.permission` 用 `anyone`、`user`、`caller`、`request` 叶子和 `all`、`any` 分组表达条件。注册和休眠恢复均拒绝缺失的必填条件、未知字段或节点、空组、空名称及错误维度。RPC 和工具的每条成功路径都须检查调用方。`all` 至少一个子项覆盖调用方，`any` 每个子项都要覆盖。

Core 与服务提供方自身满足调用方叶子。发现服务和列出工具时，具名用户条件视为可能满足。实际调用按可信父调用提供的用户权限检查全部条件，缺少可信用户时所有具名用户条件均为假。

发现结果限定为当前调用身份可访问的有效服务，并覆盖可被按需唤醒的注册快照；排除停用或未安装插件，发现过程不唤醒插件。结果按 `(priority, plugin_id, route_id)` 排序。

调用方应按已知输入与输出 Schema 选择服务，并用匹配该服务契约的 `rpc.JSON` 或 `rpc.Proto` 声明调用。

AI 阶段通过共享 Schema 识别，阶段定义保存在 Agent 契约中。

## 受控回调重入

```text
owner.RPC(method).Reentrant().Handle(handler)
owner.RPC(method).Priority(10).Handle(handler)
owner.RPC(method).Optional().Handle(handler)
RPCContext.Reentrant() bool
```

- 服务显式声明可重入。
- 重入调用继续检查直接调用方、权限、调用深度、期限和有效 Session。
- 普通服务保留原有调用环检查。
- `caller.ID` 支持角色别名 `@agent`，由 Core 按当前安装身份解析。
- `c.Reentrant()` 在本次调用的祖先插件链已包含接收方自身 ID 时返回 true。
- `Optional()` 声明允许调用方在调用级错误时跳过本服务，缺省为 required；`Descriptor.Optional` 返回该声明。Core 只保存和回传 optional，跳过策略由调用方执行。

由此支持 `A → Agent.Run → A 的钩子／工具服务`，授权范围由 A 的服务声明决定。

## 服务延续

```text
RPCContext.Continue(func(*ContinuationContext) error) error
```

- 普通 Service Handler 执行期间可以请求一次延续，用于先返回结果、再在后台完成工作。声明了增量 Schema 的流式 Service、工具与 Hook 不提供延续，Core 拒绝其登记。
- 服务 Handler 成功返回且 Core 校验输出契约通过后，Core 以带 `ServiceInvocation.continuation_of` 的请求重发到同一服务路由启动延续，调用方收到响应与延续开始执行之间没有先后保证；SDK 只运行登记的回调，不再调用原 Handler；回调成功时返回 `Matched` 的 `HandlerOutcome`，与事件延续一致。原调用失败、输出不符合契约、被取消或 Session 释放时丢弃登记。
- 延续沿用原服务调用的可信上下文：插件链、权限范围、禁止发送标记、Profile、`actor`、`default_target` 与 `chat_type`。回调作为活跃父调用发起工具调用、授权、确认、派生服务调用和发送，直接调用方仍是原调用方。回调没有入站事件。
- 定时任务等没有真实入站事件的调用，`actor` 与 `default_target` 为空，延续照常登记。工具仍按访问策略、Actor 权限与确认条件检查，需要用户权限或交互确认的工具会被拒绝；回调不能回复默认会话，也不能 `Wait`。
- 延续与事件 Handler 的延续共用 `CONTINUATION_MAX` 名额与 `CONTINUATION_TIMEOUT` 期限，延续内不能再次请求延续。
- Core 在登记响应 `ContinuationStartResponse.timeout_ms` 中返回取整毫秒的 `CONTINUATION_TIMEOUT`。原 Handler 期限加上这段时长是两端共用的保留截止时刻：Core 的延续执行期限不晚于该时刻；重发因预算不足等原因没有送达时，SDK 过了该时刻就丢弃登记的回调，Session 结束时也一并清空。事件与服务延续相同。
- 同步 RPC 仍把结果交给调用方，由调用方发送受理回执。约定异步交付的服务（例如 `turn.Run`）可以由延续发送最终消息；双方需约定谁发送最终消息，避免重复回复。

## 通用流式服务

```text
rpc.StreamJSON[In, Delta, Out](target)
owner.RPCStream(declaration)
declaration.Call(ctx, in, onDelta)
```

服务端 Handler：

```text
func(c *sdk.RPCContext, in In, emit func(Delta) error) (Out, error)
```

传输规范采用已有双向 REQUEST／RESPONSE：

- 初始请求保持在途，终态 RESPONSE 返回最终结果。
- 提供方通过与原调用绑定的增量交付接口发送数据。
- Core 根据认证 Session 和在途父调用定位接收方。
- 接收方处理完成后确认本段，`emit` 随后返回，形成背压。
- 增量按调用内顺序交付，使用独立序号。
- `onDelta` 返回错误时取消流式调用，返回值保留本地错误及已收到的远端错误。
- 取消、超时、断链沿用原调用链。
- 最终结果和错误允许同时存在。
- 沿用既有帧大小、在途预算及期限规则。

提供方的 stream_id 由 Core 分配，并与接收方 SDK 的关联 ID、认证 Session 和在途父调用绑定。伪造 ID、序号错乱或调用结束后的增量返回具体错误。

## 能力协商与调用错误

Core 广告服务发现、重入和流式传输三项 capability：能力名 `service_discover`、`service_reentrant`、`service_stream` 的版本均为 1，使用 HELLO/HELLO_ACK 的 supported/required/intersection 精确协商。Core 与 SDK 均广告支持，Core 按调用方认证 Session 的实际交集检查发现与流式请求。SDK 在登记和调用时协商所需的发现、重入和流式能力。

流式调用和发现缺能力返回 `Unsupported`；声明重入或流式服务的插件在激活前同样明确返回 `Unsupported`。

`agent.run` 与 `agent.turn.*` 调用沿用真实服务查找的错误，服务缺失为 `NotFound`；当前 Agent 角色不可用时保留原有 `Unavailable`。完整 `llm.Generate` 调用 `@agent/ai.generate`。

## 协议字段

通用协议源：

- [service.proto](../../../contracts/proto/alonabot/v1/service.proto)
- [route.proto](../../../contracts/proto/alonabot/v1/route.proto)
- [invocation.proto](../../../contracts/proto/alonabot/v1/invocation.proto)

`ServiceSpec` 声明重入（`reentrant`）、增量 Schema（`delta_schema_id`、`delta_schema_version`）与可选（`optional`）；排序使用已有的 `RouteDescriptor.priority`。`ServiceInvocation.stream_id` 由 Core 绑定真实在途调用；`ServiceInvocation.continuation_of` 只在服务延续中出现，值为原服务调用的 call_id。流式调用与增量消息的字段见 [service.proto](../../../contracts/proto/alonabot/v1/service.proto)。

父调用、Session、权限、期限、序号在 Core 边界复核；stream_id 是关联值，认证由 Session 与在途父调用提供。

## Adapter 批量入站

`core.adapter.deliver` 接收同一平台更新产生的有序事件列表，绑定实例及启动代次。请求的 `update_cursor` 具有存在性：省略时不更新、空字节序列清空。只有游标而无事件时使用 `core.adapter.cursor`。

Core 先验证整批的身份、事件声明和消息资源；错误使用从 0 开始的事件下标。验证后用同一事务写入会话、菜单成员状态及游标，再依次尝试入队并返回 `admissions`。单项入队失败不回滚事务或中断后续事件。游标已写而内存队列尚未处理时，进程退出仍可能丢失事件；该协议不提供恰好一次执行。
