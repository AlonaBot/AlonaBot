# 消息过滤与 Rule

本页说明事件路由的 `MessageFilter`、`sdk/rule` 的条件组合与错误语义，以及过滤与命令参数绑定的先后，面向按条件筛选消息的插件作者。
更新时机：`MessageFilter`、`TriggersConfig` 或 `sdk/rule` 的求值规则变化时。

## MessageFilter

事件路由的 `MessageFilter` 对 `ToMe`、`ChatTypes` 和 `WakeWordsConfig` 指定的唤醒词取或。配置 `TriggersConfig` 后，从多选字段读取触发方式，替代 `ToMe` 和 `ChatTypes`，并要求声明 `WakeWordsConfig`。

`mention` 匹配群聊中指向机器人的消息，`private` 匹配私聊，`wake_word` 检查唤醒词。只有选中 `wake_word` 才会检查词表，已由其他条件命中的消息直接通过。

## Rule

`sdk/rule` 提供 `Any`、`ToMe`、`NotCommand`、`FromAdapters`、`FromAdapterIDs`，均返回 `sdk.Rule`。

消息路由用 `rule.NotCommand()` 只匹配尚未被命令层消费的消息。自定义 Rule 可通过 `c.CommandConsumed()` 读取命令消费状态。Rule 应保持无副作用。发送、查询、平台动作或 `StopPropagation()` 放在匹配后的 Handler 中。

## 组合与错误

多个 `.Rule` 及其参数按注册顺序取与，遇到首个不匹配或错误即停止。`rule.Any(...)` 按顺序取或，遇到首个匹配或错误即返回，并保留匹配值。两种组合都保留 Rule 返回的错误。

nil 构造、nil 对象或描述、非法 ID 生成无效 Rule，由 SDK 收集注册时统一报错；构造或描述的 panic 原样传播。

## 按平台过滤消息

```go
import (
    "github.com/AlonaBot/AlonaBot/sdk"
    "github.com/AlonaBot/AlonaBot/sdk/event"
    "github.com/AlonaBot/AlonaBot/sdk/permission"
    "github.com/AlonaBot/AlonaBot/sdk/rule"
)

p.OnMessage().Filter(event.MessageFilter{ToMe: true}).
    Permission(permission.User).
    Rule(rule.FromAdapterIDs("onebot11", "telegram"), rule.NotCommand()).
    Handle(func(c *sdk.MessageContext) error { return c.Reply("hello") })
```

已依赖 Adapter 包时可写 `rule.FromAdapters(onebot11.New)`。签名为 `FromAdapters[I adapter.Instance](...func() adapter.Adapter[I]) sdk.Rule`；Go 从构造器返回类型推导 `I`，普通调用无需填写实例类型。

每个构造和 `Registry()` 在创建 Rule 时各执行一次，只读取固定平台 ID，账号实例保持未启动。

具有相同实例类型的多个构造器可同传；不同平台的实例类型通常不同，使用 `rule.Any(rule.FromAdapters(onebot11.New), rule.FromAdapters(telegram.New))` 组合。Go 函数类型按返回类型区分，异构构造器分组保持静态类型检查。

字符串形式 `FromAdapterIDs(...string)` 复制输入，适合仅持有平台 ID 或空列表的调用。需要混合时写 `rule.Any(rule.FromAdapters(onebot11.New), rule.FromAdapterIDs("telegram"))`。

## 过滤与参数绑定

Core 在调用事件路由前判断 `MessageBuilder.Filter`，插件进程在执行 Handler 前检查 Rule。Core 命中路径命令时先消费消息；如果继续调用该命令，Core 会在插件检查 Rule 前绑定参数，绑定失败时可能按命令配置回复用法。路径一旦命中，Core 就跳过后续文本匹配和 `Raw` 路由，与 Rule 结果无关。
