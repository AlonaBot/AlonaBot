# 按回调选择 Context

命令里直接使用 `c.Reply`；回调参数类型决定补全中显示的操作。各类型都实现 `context.Context`，可直接传给分类客户端，共享配置、翻译、日志和调用有效期。

| 回调 | Context | 专属操作或信息 |
| --- | --- | --- |
| 路径命令 | `CommandContext` | 命令参数、回复、停止传播、发起延续 |
| 文本匹配、Raw、新消息订阅 | `MessageContext` | 消息、回复、停止传播、发起延续 |
| 正则 | `RegexContext` | `Match`、回复、停止传播、发起延续 |
| 会话事件 | `EventContext` | 事件、回复、停止传播、发起延续 |
| 签发的按钮点击 | `ButtonContext` | 点击、回复、发起延续 |
| 账号事件 | `AccountContext` | 账号实例、事件、显式目标发送与动作 |
| 条件判断 | `RuleContext` | 只读事件、匹配、权限和命令消费信息 |
| 命令可用性判断（`AvailableWhen`） | `AvailabilityContext` | 调用方、用户、会话、平台 ID 和权限，只读判断 |
| 工具常驻可见判断（`Visible`） | `VisibilityContext` | 调用方、用户、会话、平台 ID 和权限，只读判断，禁止递归调用 `tool.List` |
| 普通 RPC、流式 RPC | `RPCContext` | `Caller`、继承的用户、会话与平台 ID、权限、`Reentrant` |
| Agent 钩子、目标检查器与观察者 | `AgentHookContext` | `Caller`、继承的用户、会话与平台 ID、权限 |
| 静态与动态任务 | `TaskContext` | 调度事件、显式目标发送与动作 |
| 发布订阅 | `SubscriptionContext` | 显式目标发送与动作 |
| 会话入站 Hook | `PreEventContext` | 事件、传播控制。可改写的事件通过返回值替换载荷 |
| 账号入站 Hook | `AccountPreEventContext` | 账号实例、显式目标操作、传播控制和载荷改写 |
| 出站 Hook | `BeforeSendContext`、`AfterSendContext` | 调用身份、`Editing`，处理消息链或发送结果 |
| 延续 | `ContinuationContext` | 事件、回复、`Wait` |

## 默认目标与回复配置

命令、平台事件与服务保留默认目标发送；缺少目标时返回 `NO_DEFAULT_TARGET`。账号事件、任务和订阅使用 `SendTo`、`Edit`、`Delete` 或显式平台动作。出站 Hook 的写操作由 Core 按既有规则拒绝。回调结束后，其 Context 和绑定的平台客户端共同失效。

以下示例使用已创建的插件 `p`：

```go
p.Command("hello").Handle(func(c *sdk.CommandContext) error {
    return c.Reply("Hello")
})
```

`Reply`、回调的自动回复和 `Stream` 使用当前会话的回复配置。`Send` 和 `SendTo` 缺省直接发送，首条回复的修饰仍可在后续 `Reply` 中使用。

需要管理员配置的富消息用 `c.Send(content, send.Options{ReplyConfig: true})`。开启 `ReplyConfig` 时，显式提及、引用和前缀也只在首条配置回复加入，转发阈值逐条生效。独立发送可用 `send.Options{Mention: true, Quote: true}`。

## 插件间自定义事件

插件间自定义事件使用 `sdk/pubsub`（协议名称和投递语义保持原样），在载荷中传递订阅方需要的目标：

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

## RPC 调用

RPC Handler 可读取继承的可信用户与会话。将结果返回调用方，由调用方回复消息或执行平台动作：

```go
p.RPC(rpc.JSON[Note, Note]("/echo")).Handle(
    func(c *sdk.RPCContext, note Note) (Note, error) {
        c.Logger().Info("echo requested", "caller", c.Caller())
        return note, nil
    })
```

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

`Wait` 返回下一条消息的事件与会话视图，`Config()` 继续读取当前延续冻结的配置快照。

## 消息路由与 Rule

消息路由用 `rule.NotCommand()` 只匹配尚未被命令层消费的消息。自定义 Rule 可直接读取命令消费状态。Rule 应保持无副作用。发送、查询、平台动作或 `StopPropagation()` 放在匹配后的 Handler 中。判断频道用 `c.ChatType() == message.ChatChannel`。

## 共享函数

共享函数按实际所需方法定义小接口或接收明确的数据；生命周期与 HTTP 保持标准 Go 接口。

## 按能力选择 SDK 包

各包的具体调用见[子包入口](route-registration.md#子包入口)。

根包 `sdk` 提供 `Plugin`、`SubPlugin`、`Scope`、`NewPlugin`、`Run`、`RunAdapter`、各 Context、`Rule`、注册 builder 和生命周期方法。按功能导入下面的包，Context 上的常用方法继续使用原名。

### `sdk/rpc`

`JSON`、`Proto`、`StreamJSON`、`Call`、`Discover`。在插件上用 `RPC` 或 `RPCStream` 登记。

### `sdk/rule`

`Any`、`ToMe`、`NotCommand`、`FromAdapters`、`FromAdapterIDs`，均返回 `sdk.Rule`。

### `sdk/visible`

`Private`、`Group`、`Has`、`FromAdapterIDs`、`Any`、`All` 均返回 `sdk.VisibilityCheck`，传给工具的 `Visible` 方法。

### `sdk/permission`

`Permission`、`Anyone`、`User`、`Admin`、`ChatAdmin`、`PermissionName`；`Or` 合并权限，`Names` 返回副本。

### `sdk/event`

`Type`、标准事件名、`Event[T]`、`MessageFilter`；用于 `On`、`OnAccount`、`PreEvent` 和 `MessageBuilder.Filter`。

### `sdk/send`

`Send`、`SendText`、`Edit`、`Delete`、`GetMessageFormats`、`Options`。

### `sdk/i18n`

包级 `T(ctx, key, args...)`；Handler 继续用 `c.T` 按 Actor 语言翻译。

### `sdk/component`

`DataDir(ctx)`、`PackageDir(ctx)`。

### `sdk/config`

`ProfileOverrides(ctx)`，读取当前覆盖的深拷贝。

### 按平台过滤消息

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

### Rule 组合与错误

多个 `.Rule` 及其参数按 AND 顺序短路；`rule.Any` 按 OR 顺序短路，并保留匹配值与错误。nil 构造、nil 对象或描述、非法 ID 生成无效 Rule，由 SDK 收集注册时统一报错；构造或描述的 panic 原样传播。

### 过滤与参数绑定

Core 在调用事件路由前判断 `MessageBuilder.Filter`，插件进程在执行 Handler 前检查 Rule。Core 命中路径命令时先消费消息；如果继续调用该命令，Core 会在插件检查 Rule 前绑定参数，绑定失败时可能按命令配置回复用法。路径一旦命中，Core 就跳过后续文本匹配和 `Raw` 路由，与 Rule 结果无关。

### 权限

权限集合为空时无需 Actor 权限，非空时匹配其中任意一个名称。`Anyone` 是空集合，`permission.Anyone.Or(permission.Admin)` 合并后只包含管理员权限。

### 发送与回执

`send` 包级函数发起独立调用，Context 同名方法关联 Handler 的 inbound、Trace、权限、取消和期限。发送接收可选的 `send.Options`，部分成功同时返回已有回执和错误。`GetMessageFormats(sid)` 返回目标的可发送格式、平台扩展和组合规则。

### 会话 SID

会话 SID 使用 `实例:类型:会话ID[#话题]`。给某个用户发私聊时，用 `message.SID(c.Instance(), message.ChatPrivate, userID, "")` 构造目标。

读取旧存储中的场景字符串时，可用 `message.ChatNameOther`、`message.ChatNamePrivate`、`message.ChatNameGroup`、`message.ChatNameChannel` 匹配场景。

### 平台动作

### 平台动作

平台动作的目标可以是 SID 或实例名，空串按动作声明选当前会话或账号。没有当前账号的后台账号动作可使用 `default_instance`。

### 消息片段

读取当前消息时，命令、消息、正则、会话入站 Hook 和延续 Context 支持 `c.GetSegments[message.ImageSegment]()` 等类型筛选。读取引用和转发见[入站引用](../reference/agent/inbound-references.md)。

### 组件目录

`component` 目录入口要求所属组件已就绪；提前调用会 panic，普通构建使用 `Metadata.Assets` 时，`PackageDir` 返回包含 `assets/` 的 Core 受管目录；省略 Assets 时返回空串。

### 翻译与配置快照

`i18n.T` 沿 Core 默认语言和 `en-US` 回退，`c.T` 优先 Actor 语言。

配置快照和 Profile 副本的语义保持不变。

### 按钮与编辑事件

按钮事件使用 `ButtonClickedPayload.CallbackID`。编辑事件可读 `EditedPayload.Chain`，需要对照原文时由插件保存。

### 不支持错误

自有入口可用 `errcode.Unsupported.New(...)` 返回不支持错误。
