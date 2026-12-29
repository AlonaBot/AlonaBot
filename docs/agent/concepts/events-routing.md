# 事件、消息与路由

本页解释事件身份、一条消息的分发顺序、命令消费与 Hook 边界、插件之间的服务调用与发布订阅及其设计原因，面向第一次阅读路由代码或设计插件协作的开发者。
更新时机：分发顺序、身份规则、Hook 可改范围、服务调用转发或发布订阅的投递语义变化时。

## 身份只信 Core

[`Event`](../../../contracts/proto/alonabot/v1/message.proto) 描述一次平台事件，`Actor` 是触发者，`Target` 唯一定位到某个 Adapter 实例下的会话或话题（[`identity.proto`](../../../contracts/proto/alonabot/v1/identity.proto)）。

Adapter 上报事件后，Core 会重写事件 ID、来源和平台权限；`Actor` 只由可信的 Adapter 元数据和 Core 策略生成，插件自报的身份一律不作依据。是否是管理员只看 Core 设置。

## 一条消息的处理顺序

同一用户在同一会话中连发消息时，Core 按接纳顺序逐条分发。前一条的整条分发链结束后，后一条才开始检查权限。`Continue` 登记的延续独立运行，长任务和延续中的 `Wait` 都不占用分发槽。不同用户、会话或话题可以并发处理。

Router 用 `Target` 的 Adapter 实例 ID、聊天 ID、话题 ID 和 `Actor` 的平台用户 ID 区分顺序。缺少目标或平台用户 ID 的事件、命令调用通知和指定接收插件的事件独立分发。Core 在入队前拦截工具确认按钮，等待确认的调用仍可收到决定。

实现见 [`internal/core/router`](../../../internal/core/router)：

1. Adapter 提交事件，Core 核对实例归属和入站消息链结构，再持久化接收游标、重建可信字段。
2. Router 按条数、字节和全局预算接纳；预算不足返回 queue full，由 Adapter 记一次丢弃。
3. 按配置文件检查会话访问，计算 user/admin 权限。
4. BeforeEvent Hook 可以改写业务载荷或终止分发；正在等待下一句话的多轮对话先取走匹配的消息。
5. 对 `message.created`，依次处理路径命令、文本匹配、Agent 消息事件、Raw 和其余消息事件。路径命令按会话前缀匹配并绑定参数。一旦识别路径命令，就跳过文本匹配和 Raw。路由返回 `STOP` 时结束分发。
6. 插件休眠时先唤醒，醒来后复核代次、路由和权限，再为接收方签发媒体令牌并调用 Handler。
7. Handler 回复时，消息服务做发送策略检查、执行 BeforeSend Hook、预留 AfterSend 容量，再调用一次 Adapter 发送。
8. AfterSend Hook 作为独立任务观察发送结果，不拖慢回复。

## 路由种类

命令、事件、Hook、服务、定时任务、HTTP 和 Bus 订阅（[`route.proto`](../../../contracts/proto/alonabot/v1/route.proto)）。命令层返回 `STOP` 时整条分发链终止；事件路由逐个执行，Handler 可以选择继续传播或停止。

## 命令消费与传播

已识别的路径命令和通过 Rule 的文本命令设置 `CommandConsumed`，Agent 及后续插件可在事件路由通过 `rule.NotCommand()` 跳过它们。Raw 订阅不计为命令，不会设置 `CommandConsumed`、不发布 `command.invoked` 也不应用命令回复修饰；需要阻断后续 Raw 或消息事件监听时，应在 Handler 内显式调用 `StopPropagation()`。命令和事件候选在各自阶段内按 `(priority, plugin_id, route_id)` 升序排列，五种文本匹配共用同一阶段。

路径索引只选择最长匹配路径的胜出者。策略拒绝后，Core 跳过被遮蔽的候选、文本匹配和 Raw，继续向 Agent 和其余事件路由分发。开启[命令拒绝提示](../../reference/management/access/settings.md#命令拒绝提示)后，允许处理已消费命令的 Agent 仍可能另外回复。会话准入拒绝、策略检查错误、无前缀匹配和声明动态可用性的命令均不触发提示。

Core 在调用事件路由前判断其消息过滤（`MessageFilter`），插件进程在执行 Handler 前检查 Rule。命中路径命令时，Core 在插件检查 Rule 前就绑定参数，绑定失败时可能按命令配置回复用法；路径一旦命中，Core 跳过后续文本匹配和 Raw，与 Rule 的结果无关。

Agent 的消息过滤与 Rule 沿用普通事件流程，提前分发给 Agent 的路由会从其余事件候选中移除。Agent 的事件 Handler 可在成功登记对话续接后调用 `StopPropagation()`，结束原消息的分发。其他事件类型沿用各自的分发顺序。

## Hook 的边界

BeforeEvent 只能改写事件载荷，不能改身份；BeforeSend 只能改写消息链，改写后重新完整预检；AfterSend 只观察。出站 Hook 内禁止再发消息，避免递归。

## 媒体

媒体不塞进普通调用，经独立的分块上传与授权通道传递，规则见[媒体传输与授权](../../reference/message/media.md)。

## 插件间通信

### 服务调用

带结果的同步调用，经 [`internal/core/broker`](../../../internal/core/broker) 转发到目标插件当前的 Session，目标休眠时按需唤醒。

服务调用继承父事件的身份与目标，见[父事件上下文](../../reference/protocol/services.md#父事件上下文)。

### 发布订阅（`sdk/pubsub`）

发布者只能用自己的命名空间，Core 接纳即返回；不持久化、不确认、不补发，离线的订阅者收不到。

## 为什么由 Core 统一转发

所有路径都经过 Core，权限、限额和审计只需要在一处实现；Hook 的可改范围被协议限死，插件之间不能互相伪造身份或发送目标。

## 登记与过滤

匹配入口与消息过滤见[消息匹配](https://alonabot.github.io/docs/advanced/matching)，Rule 见[规则](https://alonabot.github.io/docs/advanced/permissions#规则)，命令菜单的发布条件见[菜单发布条件](../../reference/protocol/builtin-services.md#菜单发布条件)。
