# 事件、消息与路由

## 身份只信 Core

[`Event`](../../../contracts/proto/alonabot/v1/message.proto) 描述一次平台事件，`Actor` 是触发者，`Target` 唯一定位到某个 Adapter 实例下的会话或话题（[`identity.proto`](../../../contracts/proto/alonabot/v1/identity.proto)）。

Adapter 上报事件后，Core 会重写事件 ID、来源和平台权限；`Actor` 只由可信的 Adapter 元数据和 Core 策略生成，插件自报的身份一律不作依据。是否是管理员只看 Core 设置。

## 一条消息的处理顺序

实现见 [`internal/core/router`](../../../internal/core/router)：

1. Adapter 提交事件，Core 核对实例归属和入站消息链结构，再持久化接收游标、重建可信字段。
2. Router 按条数、字节和全局预算接纳；预算不足返回 queue full，由 Adapter 记一次丢弃。
3. 按配置文件检查会话访问，计算 user/admin 权限。
4. PreEvent Hook 可以改写业务载荷或终止分发；正在等待下一句话的多轮对话先取走匹配的消息。
5. 对 `message.created`，依次处理路径命令、文本匹配、Agent 消息事件、Raw 和其余消息事件。路径命令按会话前缀匹配并绑定参数。一旦识别路径命令，就跳过文本匹配和 Raw。路由返回 `STOP` 时结束分发。
6. 插件休眠时先唤醒，醒来后复核代次、路由和权限，再为接收方签发媒体令牌并调用 Handler。
7. Handler 回复时，消息服务做发送策略检查、执行 BeforeSend Hook、预留 AfterSend 容量，再调用一次 Adapter 发送。
8. AfterSend Hook 作为独立任务观察发送结果，不拖慢回复。

## 路由种类

命令、事件、Hook、服务、定时任务、HTTP 和 Bus 订阅（[`route.proto`](../../../contracts/proto/alonabot/v1/route.proto)）。命令层返回 `STOP` 时整条分发链终止；事件路由逐个执行，Handler 可以选择继续传播或停止。

## 命令消费与传播

已识别的路径命令和通过 Rule 的文本命令设置 `CommandConsumed`，Agent 可在事件路由通过 `rule.NotCommand()` 跳过它们。命令和事件候选在各自阶段内按 `(priority, plugin_id, route_id)` 升序排列，五种文本匹配共用同一阶段。

Agent 的消息过滤与 Rule 沿用普通事件流程，提前分发给 Agent 的路由会从其余事件候选中移除。Agent 的事件 Handler 可在成功登记对话续接后调用 `StopPropagation()`，结束原消息的分发。其他事件类型沿用各自的分发顺序。

## Hook 的边界

PreEvent 只能改写事件载荷，不能改身份；BeforeSend 只能改写消息链，改写后重新完整预检；AfterSend 只观察。出站 Hook 内禁止再发消息，避免递归。

## 跨插件协作

### 服务调用

带结果的同步调用，经 [`internal/core/broker`](../../../internal/core/broker) 转发到目标插件当前的 Session，目标休眠时按需唤醒。

`InvocationContext` 继承父事件的 `actor`、`default_target` 和 `chat_type`；Service Handler 通过 `RPCContext` 的 `c.User()`、`c.Session()` 和 `c.ChatType()` 读取。没有真实入站事件时，`chat_type` 为 `UNSPECIFIED`。

### 发布订阅（`sdk/pubsub`）

发布者只能用自己的命名空间，Core 接纳即返回；不持久化、不确认、不补发，离线的订阅者收不到。

## 媒体

媒体不塞进普通调用。上传按 1 MiB 分块并在提交时校验 SHA-256，得到绑定所有者 Session 和消费范围的 `MediaRef`；授权只能等同或收窄（[`media.proto`](../../../contracts/proto/alonabot/v1/media.proto)）。

## 为什么由 Core 统一转发

所有路径都经过 Core，权限、限额和审计只需要在一处实现；Hook 的可改范围被协议限死，插件之间不能互相伪造身份或发送目标。

## 匹配器注册

`Plugin` 和 `SubPlugin` 提供下表的匹配入口。`CommandGroup` 组织路径命令，提供 `Command`、`Group` 和 `Permission`。其他路由见[回调和服务登记](../development/route-registration.md#命令组与权限)。

[各 builder](../../../sdk/builders.go) 共用内部注册状态。`Permission`、`Priority` 和 `Rule` 保留当前组装器类型。`Continue()` 返回对应的延续组装器，随后用 `Handle` 登记回调。

| 注册入口 | 返回类型 | 其他选项 |
| --- | --- | --- |
| `Command` | `*CommandBuilder` | `Menu`、`Alias`、`Args`、`Optional`、`RawTail`、`Description`、`UsageKey`、`Silent` |
| `Keyword` | `*TextBuilder` | `ID`、`IgnoreCase` |
| `StartsWith` | `*TextBuilder` | `ID`、`IgnoreCase` |
| `EndsWith` | `*TextBuilder` | `ID`、`IgnoreCase` |
| `FullMatch` | `*TextBuilder` | `ID`、`IgnoreCase` |
| `Regex` | `*RegexBuilder` | `ID`，忽略大小写用表达式标记 `(?i)` |
| `Raw` | `*RawBuilder` | `ID` |

`Regex(".*")` 仍在文本命令阶段执行。在 `On(MessageCreated).Rule(...)` 内执行的正则随事件路由排序。

## 消息过滤与 Rule

事件路由的 `MessageFilter` 对 `ToMe`、`ChatTypes` 和 `WakeWordsConfig` 指定的唤醒词取或。配置 `TriggersConfig` 后，从多选字段读取触发方式，替代 `ToMe` 和 `ChatTypes`，并要求声明 `WakeWordsConfig`。

`mention` 匹配群聊中指向机器人的消息，`private` 匹配私聊，`wake_word` 检查唤醒词。只有选中 `wake_word` 才会检查词表，已由其他条件命中的消息直接通过。

多个 `Rule` 按注册顺序取与，遇到首个不匹配或错误即停止。`rule.Any(...)` 按顺序取或，遇到首个匹配或错误即返回。两种组合都保留 Rule 返回的错误。

## 命令菜单

路径命令通过 `Menu()` 参与菜单发布。Core 使用生效的主名称，要求它只有一个词且在命令索引中胜出。管理员改名后重新按该条件判断。发布还取决于会话是否启用 `/` 前缀、命令和会话的权限策略、Profile 是否启用、Adapter 实例准入，以及平台是否支持菜单同步。
