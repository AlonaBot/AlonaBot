# Choose Context by callback

Use `c.Reply` directly in commands. The callback parameter type determines which operations appear in completion. Every type implements `context.Context` and shares configuration, translation, logging, and the invocation lifetime.

| Callback | Context | Specific operations or information |
| --- | --- | --- |
| Commands and text matches | `CommandContext` | `Match`, replies, propagation, starting continuations |
| Platform events and buttons | `EventContext` | Platform event, replies, propagation, starting continuations |
| Rules | `RuleContext` | Event, matches, command consumption, propagation |
| Services and streaming services | `ServiceContext` | `Caller`, inherited user and conversation, replies |
| Static and dynamic tasks | `TaskContext` | Scheduled event, explicit-target sends and actions |
| Publish/subscribe | `SubscriptionContext` | Explicit-target sends and actions |
| Inbound hooks | `PreEventContext` | Event, propagation, rewritten payload returned by the handler |
| Outbound hooks | `BeforeSendContext`, `AfterSendContext` | Invocation identity, `Editing`, message chain or send result |
| Continuations | `ContinuationContext` | Platform event, replies, `Wait` |

Commands, platform events, and services retain default-target sends, returning `NO_DEFAULT_TARGET` when no target exists. Tasks and subscriptions use `SendTo`, `Edit`, `Delete`, or explicit platform actions. Core retains its existing rejection of outbound-hook writes. The Context and bound Adapter client expire together when the callback returns.

The following examples use an existing plugin `p`:

```go
p.Command("hello").Handle(func(c *sdk.CommandContext) error {
    return c.Reply("Hello")
})
```

Custom cross-plugin events use `sdk/pubsub`. Include the subscriber's destination in the payload:

```go
type Note struct { Session, Text string }
var notes = pubsub.Define[Note]("notes/published")

pubsub.Subscribe(p, notes).Handle(func(c *sdk.SubscriptionContext, note Note) error {
    _, err := c.SendTo(note.Session, message.Text(note.Text))
    return err
})
// In the publishing plugin with ID notes:
// _, err := notes.Publish(c, Note{Session: c.Session(), Text: "Saved"})
```

Services retain direct replies and receive the inherited trusted identity and conversation:

```go
service.Serve(p, service.JSON[Note, Note]("/echo")).Handle(
    func(c *sdk.ServiceContext, note Note) (Note, error) {
        c.Logger().Info("echo requested", "caller", c.Caller())
        return note, nil
    })
```

Handlers that wait for another message use the continuation type. Callbacks passed to `c.Continue(fn)` use the same type:

```go
p.Command("ask").Continue().Handle(func(c *sdk.ContinuationContext) error {
    if err := c.Reply("Your answer?"); err != nil { return err }
    next, err := c.Wait(time.Minute)
    if err != nil { return err }
    return next.Reply(next.Text())
})
```

To migrate, replace the `sdk/bus` import with `sdk/pubsub` and update callback and shared-function parameters using the table above. Shared functions accept small interfaces for the methods they need or explicit data. Lifecycle and HTTP callbacks keep standard Go interfaces. Wire names and delivery semantics remain unchanged.
