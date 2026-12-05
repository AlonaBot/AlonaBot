# 事件、消息与路由

**身份只信 Core**：[`Event`](../../../contracts/proto/alonabot/v1/message.proto) 描述一次平台事件，`Actor` 是触发者，`Target` 唯一定位到某个 Adapter 实例下的会话或话题（[`identity.proto`](../../../contracts/proto/alonabot/v1/identity.proto)）。Adapter 上报事件后，Core 会重写事件 ID、来源和平台权限；`Actor` 只由可信的 Adapter 元数据和 Core 策略生成，插件自报的身份一律不作依据。是否是管理员只看 Core 设置。

**一条消息的处理顺序**（[`internal/core/router`](../../../internal/core/router)）：

1. Adapter 提交事件，Core 核对实例归属和入站消息链结构，再持久化接收游标、重建可信字段。
2. Router 按条数、字节和全局预算接纳；预算不足返回 queue full，由 Adapter 记一次丢弃。
3. 按配置文件检查会话访问，计算 user/admin 权限。
4. PreEvent Hook 可以改写业务载荷或终止分发；正在等待下一句话的多轮对话先取走匹配的消息。
5. 按当前会话的前缀匹配路径命令并绑定参数；未识别路径命令时，先执行正则、关键词、前缀、后缀和完整文本匹配，再交给 Agent 的消息事件路由。Agent 返回 `STOP` 后结束分发，否则继续 Raw 和其余消息事件。
6. 插件休眠时先唤醒，醒来后复核代次、路由和权限，再为接收方签发媒体令牌并调用 Handler。
7. Handler 回复时，消息服务做发送策略检查、执行 BeforeSend Hook、预留 AfterSend 容量，再调用一次 Adapter 发送。
8. AfterSend Hook 作为独立任务观察发送结果，不拖慢回复。

**路由种类**：命令、事件、Hook、服务、定时任务、HTTP 和 Bus 订阅（[`route.proto`](../../../contracts/proto/alonabot/v1/route.proto)）。命令层返回 `STOP` 时整条分发链终止；事件路由逐个执行，Handler 可以选择继续传播或停止。

**命令消费与传播**：已识别的路径命令和通过 Rule 的文本命令设置 `CommandConsumed`，Agent 可通过 `rule.NotCommand()` 跳过它们。各阶段内按 `(priority, plugin_id, route_id)` 排序。Agent 的消息过滤与 Rule 沿用普通事件流程，每条消息只交付一次；Agent 未接纳时，Raw 和普通事件继续处理。其他事件类型保持原有分发顺序。

**Hook 的边界**：PreEvent 只能改写事件载荷，不能改身份；BeforeSend 只能改写消息链，改写后重新完整预检；AfterSend 只观察。出站 Hook 内禁止再发消息，避免递归。

**跨插件协作**：

- **服务调用**：带结果的同步调用，经 [`internal/core/broker`](../../../internal/core/broker) 转发到目标插件当前的 Session，目标休眠时按需唤醒。`InvocationContext` 继承父事件的 `actor`、`default_target` 和 `chat_type`；Service Handler 通过 `ServiceContext` 的 `c.User()`、`c.Session()` 和 `c.ChatType()` 读取。没有真实入站事件时，`chat_type` 为 `UNSPECIFIED`。
- **发布订阅（`sdk/pubsub`）**：发布者只能用自己的命名空间，Core 接纳即返回；不持久化、不确认、不补发，离线的订阅者收不到。

**媒体**：媒体不塞进普通调用。上传按 1 MiB 分块并在提交时校验 SHA-256，得到绑定所有者 Session 和消费范围的 `MediaRef`；授权只能等同或收窄（[`media.proto`](../../../contracts/proto/alonabot/v1/media.proto)）。

**为什么**：所有路径都经过 Core，权限、限额和审计只需要在一处实现；Hook 的可改范围被协议限死，插件之间不能互相伪造身份或发送目标。
