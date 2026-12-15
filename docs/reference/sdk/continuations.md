# 延续与等待下一条消息

本页说明延续回调的登记方式、`Wait` 的返回值与配置快照，面向编写多轮对话的插件作者。
更新时机：延续组装器、`ContinuationContext` 或 `Wait` 语义变化时。

## 等待下一条消息

等待下一条消息的 Handler 使用延续类型；`c.Continue(fn)` 的函数参数同样使用该类型：

```go
p.Command("ask").Continue().Handle(func(c *sdk.ContinuationContext) error {
    if err := c.Reply("Your answer?"); err != nil { return err }
    next, err := c.Wait(time.Minute)
    if err != nil { return err }
    return next.Reply(next.Text())
})
```

## 返回值与配置

`Wait` 返回下一条消息的事件与会话视图，`Config()` 继续读取当前延续冻结的配置快照。

各路由的延续回调类型见[命令登记](command-registration.md#命令参数与回调)。
