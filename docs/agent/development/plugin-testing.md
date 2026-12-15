# 插件测试

本页说明用 `plugintest` 在 `go test` 中启动真实 Core 测试插件的写法，面向编写插件测试或维护测试套件的贡献者。
更新时机：`plugintest` 的入口、投递方法或发送记录接口变化时。

测试插件时，从 `plugintest.New(t)` 开始登记插件和配置，再调用 `Start()` 启动测试套件。

```go
h := plugintest.New(t).Plugin(p).Config(p, cfg).Admin("owner").Start()
```

在 `plugintest` 中用 `h.Event(chat, user, definition, payload)` 投递 Adapter 扩展事件。直接保留 `event.Event[T](name, version)` 返回的 `event.Definition[T]`，并传入类型为 `T` 的载荷值。

标准消息用 `h.Message(chat, user, content)`，按钮用 `h.Click(user, sent, actionID)`，连接现有 Core 时用 `connection.Event(ctx, incoming)` 注入完整标准事件。

`Harness.TakeBackgroundSends()` 与 `Harness.WaitBackgroundSends(...)` 取走后台发送记录，之后的调用只返回尚未取走的记录。

插件测试的 `Result.RequireReply` 检查 Handler 错误与单次发送的文本。

测试套件自身的测试入口见[已有测试入口](verification.md#已有测试入口)。
