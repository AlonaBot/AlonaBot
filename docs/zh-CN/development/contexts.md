# 按回调选择 Context

命令里直接使用 `c.Reply`；回调参数类型决定补全中显示的操作。各类型都实现 `context.Context`，可直接传给分类客户端，共享配置、翻译、日志和调用有效期。

| 回调 | Context | 专属操作或信息 |
| --- | --- | --- |
| 命令、文本匹配 | `CommandContext` | `Match`、回复、停止传播、发起延续 |
| 平台事件、按钮 | `EventContext` | 平台事件、回复、停止传播、发起延续 |
| 条件判断 | `RuleContext` | 事件、匹配、命令消费信息和传播控制 |
| 服务、流式服务 | `ServiceContext` | `Caller`、继承的用户与会话、回复 |
| 静态与动态任务 | `TaskContext` | 调度事件、显式目标发送与动作 |
| 发布订阅 | `SubscriptionContext` | 显式目标发送与动作 |
| 入站 Hook | `PreEventContext` | 事件、传播控制，返回改写后的载荷 |
| 出站 Hook | `BeforeSendContext`、`AfterSendContext` | 调用身份、`Editing`，处理消息链或发送结果 |
| 延续 | `ContinuationContext` | 平台事件、回复、`Wait` |

命令、平台事件与服务保留默认目标发送；缺少目标时返回 `NO_DEFAULT_TARGET`。任务和订阅使用 `SendTo`、`Edit`、`Delete` 或显式平台动作。出站 Hook 的写操作由 Core 按既有规则拒绝。回调结束后，其 Context 和绑定的平台客户端共同失效。

以下示例使用已创建的插件 `p`：

```go
p.Command("hello").Handle(func(c *sdk.CommandContext) error {
    return c.Reply("Hello")
})
```

插件间自定义事件使用 `sdk/pubsub`，在载荷中传递订阅方需要的目标：

```go
type Note struct { Session, Text string }
var notes = pubsub.Define[Note]("notes/published")

pubsub.Subscribe(p, notes).Handle(func(c *sdk.SubscriptionContext, note Note) error {
    _, err := c.SendTo(note.Session, message.Text(note.Text))
    return err
})
// 在 ID 为 notes 的发布插件中调用：
// _, err := notes.Publish(c, Note{Session: c.Session(), Text: "Saved"})
```

服务保留直接回复，并接收继承的可信用户与会话：

```go
service.Serve(p, service.JSON[Note, Note]("/echo")).Handle(
    func(c *sdk.ServiceContext, note Note) (Note, error) {
        c.Logger().Info("echo requested", "caller", c.Caller())
        return note, nil
    })
```

等待下一条消息的 Handler 使用延续类型；`c.Continue(fn)` 的函数参数同样使用该类型：

```go
p.Command("ask").Continue().Handle(func(c *sdk.ContinuationContext) error {
    if err := c.Reply("Your answer?"); err != nil { return err }
    next, err := c.Wait(time.Minute)
    if err != nil { return err }
    return next.Reply(next.Text())
})
```

从旧接口迁移时，将 `sdk/bus` 改为 `sdk/pubsub`，并按上表修改回调和共享函数的参数。共享函数按实际所需方法定义小接口或接收明确的数据；生命周期与 HTTP 保持标准 Go 接口。协议名称和投递语义保持原样。
