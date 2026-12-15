# 插件间发布订阅

本页说明 `sdk/pubsub` 的主题声明、发布与订阅回调，面向在插件之间传递自定义事件的插件作者。
更新时机：`pubsub.Topic`、订阅回调或投递语义变化时。

## 声明与订阅

插件间自定义事件使用 `sdk/pubsub`，在载荷中传递订阅方需要的目标：

```go
type Note struct { Session, Text string }
var notes = pubsub.Topic[Note]("notes/published")

p.Subscribe(notes).Handle(func(c *sdk.SubscriptionContext, note Note) error {
    _, err := c.SendTo(note.Session, message.Text(note.Text))
    return err
})
// 在 ID 为 notes 的发布插件中调用：
// _, err := notes.Publish(c, Note{Session: c.Session(), Text: "Saved"})
```

订阅回调使用 `SubscriptionContext`，只能显式指定目标发送或执行动作。

投递语义见[事件、消息与路由](../../agent/concepts/plugin-communication.md#发布订阅sdkpubsub)。
