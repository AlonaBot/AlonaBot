# 事件、消息与路由

本页说明 Core 怎样确定一个事件来自谁、按什么顺序交给组件，以及插件之间怎样通信，面向第一次阅读路由代码或设计插件协作的开发者。
更新时机：分发顺序、身份规则、Hook 可以修改的内容、服务调用或发布订阅的投递方式变化时。

## 身份只信 Core

[`Event`](../../contracts/proto/alonabot/v1/message.proto) 描述一次平台事件。其中 `Actor` 是触发者，`Target` 指向某个 Adapter 实例下的会话或话题，定义见 [`identity.proto`](../../contracts/proto/alonabot/v1/identity.proto)。

Adapter 上报事件后，Core 重写事件 ID、来源和平台权限。插件自己报告的身份不作依据。某个用户是不是机器人管理员，只看 Core 设置。

## 一条消息的处理顺序

下面是一条消息经过的步骤，实现见 [`internal/core/router`](../../internal/core/router)：

1. **接收。** Core 核对实例归属和消息结构，保存接收游标，写入可信身份。
2. **排队。** Router 检查队列预算。预算不足时拒绝事件，由 Adapter 记录一次丢弃。
3. **检查会话。** 按配置文件判断这个会话能否使用机器人，再计算用户的权限。
4. **BeforeEvent Hook。** 可以改写消息内容，也可以结束分发。
5. **多轮对话。** 有插件正在等待这个用户的下一句话时，消息交给它，分发结束。
6. **命令。** 先找路径命令，没有找到时再尝试文本匹配。
7. **Agent。** 调用 Agent 的消息事件路由。
8. **其余消息事件。** 调用其他组件的消息事件路由。

从第 6 步起，任何一条路由返回 `STOP` 都会结束分发。其他类型的事件没有第 5～7 步。

调用组件前，Core 先唤醒休眠的组件，再核对一次代次、路由和权限，然后签发媒体令牌。组件回复时经过的步骤见[发送步骤](../architecture/runtime/message-delivery.md#发送步骤)。

### 同一用户的消息按顺序处理

同一用户在同一会话或话题中连续发送的消息逐条处理。前一条的分发全部结束后，后一条才开始。不同用户、会话或话题的消息可以同时处理。

以下内容不参与排队：

- `Continue` 登记的延续，所以长任务和多轮等待不会挡住后面的消息。
- 没有目标或平台用户 ID 的事件、命令调用通知，以及指定了接收插件的事件。
- 工具确认按钮的点击，否则正在等待确认的调用会挡住用户的决定。

排队和计时的规则见[事件排队与计时](../architecture/runtime/message-delivery.md#事件排队与计时)。

## 命令怎样匹配

Core 按会话的命令前缀识别路径命令，只选择匹配路径最长的一条。文本匹配有正则、关键词、前缀、后缀和全文五种，与事件路由一样，按 `(priority, plugin_id, route_id)` 升序尝试。

识别到路径命令后，无论它是否被拒绝或执行失败，Core 都不再尝试文本匹配，也不会改为调用被它遮蔽的命令。消息仍会交给 Agent 和其余事件路由，除非命令返回 `STOP`。

识别到路径命令，或文本命令通过 Rule 检查后，消息带上 `CommandConsumed` 标记。Agent 通过 `rule.NotCommand()` 跳过这些消息，避免对命令再回复一次。Agent 没有使用这条规则时，仍可能在[命令拒绝提示](../reference/management/access/settings.md#命令拒绝提示)之外另外回复。

过滤分两处执行：Core 在调用前判断路由声明的消息过滤（`MessageFilter`），组件进程在执行 Handler 前检查 Rule。路径命令在检查 Rule 前就绑定参数，绑定失败时可能按命令配置回复用法。用法见[消息匹配](https://alonabot.github.io/docs/advanced/matching)与[规则](https://alonabot.github.io/docs/advanced/permissions#规则)。

## 从 Raw 迁移到 OnMessage

旧插件二进制注册 `COMMAND_MATCH_RAW`（编号 3）时，Core 会以 `INVALID_ARGUMENT` 拒绝整份注册。请升级 SDK，把源码中的 `Plugin.Raw()` 或 `SubPlugin.Raw()` 改为 `OnMessage()`，重新构建并替换插件。

- **命令消费。** 原先识别到路径命令就跳过 Raw。`OnMessage()` 默认接收继续传播的消息，自身不消费命令。加上 `.Rule(rule.NotCommand())` 会跳过路径命令和通过 Rule 的文本匹配。
- **顺序。** 原先 Raw 在 Agent 之后、其他消息事件之前执行。迁移后，插件与其他消息事件一起排序。用 `.Priority(...)` 调整先后，数值越小越早执行。
- **权限。** 事件路由不继承子插件的默认权限，也不受[命令策略覆盖](../reference/management/conversations/policies.md#约束范围)。请在路由上用 `.Permission(...)` 显式声明所需权限。

## Hook 的边界

| Hook | 可以做什么 |
| --- | --- |
| BeforeEvent | 改写事件内容，结束分发。不能修改身份 |
| BeforeSend | 改写要发送的消息，拒绝发送。改写后的消息重新检查 |
| AfterSend | 只观察发送结果，不影响回复 |

BeforeSend 和 AfterSend 中不能再发送消息，避免无限循环。

## 插件间通信

- **服务调用**是等待结果的调用，由 [`internal/core/broker`](../../internal/core/broker) 转发，目标休眠时先唤醒。被调用的插件看到的仍是最初触发事件的用户和会话，见[父事件上下文](../reference/protocol/services.md#父事件上下文)。
- **发布订阅**只通知，不等待处理。Core 接纳后立即返回，不保存、不确认，也不补发，离线的订阅者收不到。插件只能在自己的命名空间中发布。

媒体不放进普通调用，使用独立的分块上传和授权，见[媒体传输与授权](../reference/message/media.md)。

## 为什么由 Core 统一转发

所有消息和调用都经过 Core，所以权限、限额和审计只需要实现一次。插件之间没有直接连接，也就不能互相伪造身份或发送目标。
