# 服务调用与流式传输

本页说明 Core 如何转发组件之间的服务调用，面向实现 SDK 或排查服务调用的维护者。
更新时机：服务目标格式、Schema 规则、能力名或服务相关协议字段变化时。

声明、注册和调用服务的写法见[类型化 RPC](https://alonabot.github.io/docs/advanced/services#typed-rpc)。各 SDK 入口使用的服务名见[SDK 包与服务目标](../agent/README.md#sdk-包与服务目标)。转发由 [`internal/core/broker`](../../../internal/core/broker) 实现，字段见 [service.proto](../../../contracts/proto/alonabot/v1/service.proto)、[route.proto](../../../contracts/proto/alonabot/v1/route.proto) 与 [invocation.proto](../../../contracts/proto/alonabot/v1/invocation.proto)。

## 服务目标与登记

服务的调用目标是 `plugin_id/service_name`。组件注册时只提交服务名，所属组件由 Core 按认证 Session 确定，不能冒充其他组件。

同一个服务的完整与流式版本分别注册为两个目标。

## 父事件上下文

服务调用继承父调用的用户（`actor`）、会话（`default_target`）和会话类型（`chat_type`）。这些值取自 Core 的记录，不采用组件回传的同名值。

定时任务等没有入站事件的调用中，用户与会话为空，`chat_type` 为 `UNSPECIFIED`。

## Schema 标识与编码

Core 按 Schema ID 和版本核对请求与响应：

- **JSON** 的 Schema ID 为 `包导入路径.类型名`，例如 `github.com/AlonaBot/AlonaBot/sdk/agent.RunRequest`。版本缺省为 1，由类型的 `SchemaVersion()` 覆盖。
- **Protobuf** 使用消息描述符的名称，版本固定为 1。

`go build` 与 `alonabot build` 使用同一套规则推导 Schema。

## 访问权限

`RouteDescriptor.permission` 是一棵条件树：叶子为 `anyone`、`user`、`caller` 或 `request`，用 `all` 和 `any` 组合。

注册和从休眠恢复时，Core 检查整棵树。缺少必填条件、有未知字段、分组为空或条件不适用于这类路由时拒绝注册。服务和工具的每条放行路径都必须检查调用方：

- `all` 中至少有一项检查调用方。
- `any` 中的每一项都要检查调用方。

判断时，Core 与提供方自己总能通过调用方条件。用户条件按父调用中的可信用户判断，没有可信用户时不成立。

## 服务发现

`core.service.discover` 返回当前调用方可以调用的服务。

- **筛选**：可以按输入、输出的 Schema ID 与版本筛选，空 ID 或零版本表示不限。
- **范围**：包括休眠组件的服务，查询不会唤醒它们。停用或卸载的组件不在其中。
- **用户条件**在查询时视为可能满足，实际调用时才判断。因此能查到的服务，调用时仍可能返回 `PERMISSION_DENIED`。
- **排序**：依次按 `priority`、`plugin_id`、`route_id` 升序。

`delta_schema_id` 为空的是普通服务，不为空的是流式服务。

## 受控回调重入

调用链中已经出现过的组件不能再被调用，Core 返回 `CALL_CYCLE`。服务声明 `reentrant` 后不受这个限制，因此插件调用 Agent 时，Agent 可以回调这个插件的钩子和工具。

重入只放开循环检查。调用方权限、期限、Session 与调用深度照常检查，深度上限为 `CALL_CHAIN_MAX_DEPTH`。

`optional` 声明调用失败时可以跳过这个服务。Core 只保存和返回它，是否跳过由调用方决定。

## 服务延续

普通服务可以先返回结果，再用一次延续在后台继续工作。流式服务、工具与 Hook 不支持延续。

### 启动

1. Handler 运行期间，SDK 用 `core.continuation.start` 登记，每次调用只能登记一次。
2. Handler 成功返回，且结果符合输出 Schema 后，Core 用同一路由再发一次请求，`continuation_of` 为原调用的 `call_id`。
3. SDK 执行登记的回调，不会再次执行 Handler。

延续可能在调用方收到响应之前开始。原调用失败、被取消或 Session 结束时，登记作废。

### 上下文

延续沿用原调用的用户、会话、配置文件、权限范围和禁止发送标记，没有入站事件。

原调用没有用户与会话时，延续仍可运行，但不能回复会话或等待下一条消息，需要用户权限或确认的工具会被拒绝。

### 限额与期限

延续与事件 Handler 的延续共用限额：每个 Session 最多 `CONTINUATION_MAX` 个，每个最长运行 `CONTINUATION_TIMEOUT`。延续中不能再登记延续。

登记的响应带有 `timeout_ms`。原 Handler 的期限加上这段时间，是双方共用的截止时刻：Core 最晚在此时结束延续，SDK 到时仍没有收到请求就丢弃回调。

## 通用流式服务

流式调用在返回最终结果之前，可以逐段发送增量：

1. 调用方通过 `core.service.stream.call` 发起调用，请求在返回最终结果之前一直有效。
2. 提供方通过 `core.service.stream.emit` 发送一段增量，Core 转发给调用方。
3. 调用方处理完这一段后确认，提供方才能发送下一段。

- **顺序**：增量序号从 0 开始连续递增。编号、编码或 Schema 不符时返回 `INVALID_ARGUMENT`。
- **归属**：提供方看到的 `stream_id` 由 Core 分配，只用来核对是不是同一条流。Core 按 Session 和仍在进行的父调用确认发送方，调用结束后再发增量返回 `NOT_FOUND`。
- **中止**：调用方处理增量时出错会取消整个调用。SDK 同时返回本地错误和已经收到的远端错误。
- **部分结果**：最终结果可以与错误同时返回。

帧大小、在途限额与期限沿用[调用规则](session.md#调用与取消)。

## 能力协商与调用错误

发现、重入和流式各对应一项[协议能力](versioning.md#握手时的协商)。没有协商到时返回 `UNSUPPORTED`：

- **发现与流式调用**在请求时检查。流式调用要求调用方与提供方都支持。
- **提供重入或流式服务的组件**在激活前检查，缺少能力时启动失败。

## Adapter 批量入站

`core.adapter.deliver` 一次提交同一平台更新产生的全部事件，事件按发生顺序排列。

1. **校验**：任何一条事件不合法就拒绝整批，错误中的事件下标从 0 开始。
2. **保存**：会话、菜单成员状态与游标在同一事务中写入。省略 `update_cursor` 时保留原游标，传空字节时清空。
3. **入队**：依次放入内存队列，`admissions` 按顺序返回每条是否成功。某条失败不影响后面的事件，也不回滚已经保存的内容。

保存之后、处理之前进程退出时，事件会丢失，协议不保证恰好处理一次。只更新游标、没有事件时使用 `core.adapter.cursor`。
