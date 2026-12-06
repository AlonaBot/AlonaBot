# Choose Context by callback

Use `c.Reply` directly in commands. The callback parameter type determines which operations appear in completion. Every type implements `context.Context` and shares configuration, translation, logging, and the invocation lifetime.

| Callback | Context | Specific operations or information |
| --- | --- | --- |
| Commands and text matches | `CommandContext` | `Match`, replies, propagation, starting continuations |
| Platform events and buttons | `EventContext` | Platform event, replies, propagation, starting continuations |
| Rules | `RuleContext` | Event, matches, command consumption, propagation |
| Unary and streaming RPC | `RPCContext` | `Caller`, inherited user and conversation, replies |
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
rpc.Register(p, rpc.JSON[Note, Note]("/echo")).Handle(
    func(c *sdk.RPCContext, note Note) (Note, error) {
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

## Choose SDK packages by capability

The root `sdk` package keeps `Plugin`, `Registrar`, `NewPlugin`, `Run`, `RunAdapter`, Context types, `Rule`, registration builders and lifecycle methods. Import the package for each capability; common Context methods keep their names.

| Package | Public entry points |
| --- | --- |
| `sdk/rpc` | `JSON` / `Proto` / `StreamJSON`, `Register` / `RegisterStream`, `Call`, `Discover` |
| `sdk/rule` | `Any`, `ToMe`, `NotCommand`, `FromAdapters`, `FromAdapterIDs`; each returns `sdk.Rule` |
| `sdk/permission` | `Permission`, `Anyone`, `User`, `Admin`, `ChatAdmin`, `PermissionName`; `Or` merges names and `Names` returns a copy |
| `sdk/event` | `Type`, standard event names, `AdapterEvent[T]`, `MessageFilter`; accepted by `On`, `PreEvent` and `EventBuilder.Filter` |
| `sdk/send` | `Send`, `SendText`, `Edit`, `Delete`, `ReadNodes`, `DescribeMessage`, `CheckMessage`, `Option`, `Via`, `RequireOriginalSegmentIndexes` |
| `sdk/i18n` | Package-level `T(ctx, key, args...)`; handlers keep `c.T` for Actor-aware translation |
| `sdk/component` | `DataDir(ctx)`, `PackageDir(ctx)` |
| `sdk/config` | `ProfileOverrides(ctx)`, returning a deep copy of current overrides |

```go
import (
    "github.com/AlonaBot/AlonaBot/sdk"
    "github.com/AlonaBot/AlonaBot/sdk/event"
    "github.com/AlonaBot/AlonaBot/sdk/permission"
    "github.com/AlonaBot/AlonaBot/sdk/rule"
)

p.On(event.MessageCreated).
    Permission(permission.User).
    Rule(rule.FromAdapterIDs("onebot11", "telegram"), rule.NotCommand()).
    Handle(func(c *sdk.EventContext) error { return c.Reply("hello") })
```

When Adapter packages are already dependencies, use `rule.FromAdapters(onebot11.New)`. Its signature is `FromAdapters[I adapter.Instance](...func() adapter.Adapter[I]) sdk.Rule`; Go infers `I` from the constructor return type, so ordinary calls need no instance type argument. Each constructor and `Registry()` runs once when creating the Rule, reading only the fixed platform ID and leaving account instances unstarted. Constructors with the same instance type can share a call. Different platforms usually use different instance types: combine them with `rule.Any(rule.FromAdapters(onebot11.New), rule.FromAdapters(telegram.New))`. Go distinguishes function types by their return types, so heterogeneous constructors stay in separate statically checked calls. `FromAdapterIDs(...string)` copies its input and also supports empty lists. Mix the forms with `rule.Any(rule.FromAdapters(onebot11.New), rule.FromAdapterIDs("telegram"))`.

Multiple `.Rule` calls and arguments use ordered AND short-circuiting; `rule.Any` uses ordered OR short-circuiting and preserves the match value and error. Nil constructors, objects or descriptors and invalid IDs yield an invalid Rule rejected during SDK registration collection. Constructor and descriptor panics propagate.

The SDK evaluates Rules before running a Handler and skips that Handler when the platform does not match. A command path match consumes the message in Core. If Core proceeds with the call, it binds the arguments before the SDK evaluates Rules and may reply with usage if binding fails, depending on the command's configuration. A path match skips later text matching and `Raw` routes regardless of the Rule result. Core still checks `EventBuilder.Filter` before calling the event route.

Package-level `send` functions make independent calls. Context methods retain the Handler inbound, Trace, permissions, cancellation and deadline. Both accept `send.Option` and preserve partial results alongside complete errors. Platform actions remain in `sdk/action`; `action.Caller` and `AdapterClient` accept the same option type.

`component` directory access requires the owning component to be ready; earlier calls panic. Library-mode `PackageDir` returns an empty string. `i18n.T` falls back through the Core default locale and `en-US`; `c.T` starts with the Actor locale. Configuration snapshots and Profile copies keep their existing semantics.

Legacy root types and functions remain available as aliases or thin wrappers marked `Deprecated`. `sdk.Permission` and `permission.Permission`, `sdk.EventType` and `event.Type`, `sdk.MessageFilter` and `event.MessageFilter`, and `sdk.SendOption` and `send.Option` are directly assignable. Use category packages for new code and migrate existing calls incrementally.
