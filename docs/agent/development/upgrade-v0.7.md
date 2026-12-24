# 升级到 v0.7

从 v0.6 升级时，按下表修改组件源码、共享声明、测试替身和配置 Schema，重新生成绑定并成套构建 Core 与组件。使用过开发版协议 3 的组件也要重建。部署、备份和回退见[升级到组件协议 3.0](upgrade-component-protocol-3.md)。

## 路由权限

注册入口统一使用 `.Permission(...)`，按原分组组合条件。`a.Or(b).And(c)` 表示 `(a 或 b) 且 c`。**`permission.Anyone.Or(permission.Admin)` 现在等于任何人**。请检查所有用零值开始累加 `Or` 的代码，改从第一项实际条件开始。

- 命令默认 `permission.User`，可继承命令组和子插件设置。按钮默认 `permission.Anyone`。会话事件、`Has` 和 `visible.Has` 也使用 `permission.Permission`。多项同时满足用 `permission.Admin.And(permission.ChatAdmin)`。平台 `Implies` 只接受单名权限或平台定义，组合条件会被拒绝。
- RPC 和 RPCStream 默认 `caller.Self`。工具必须显式声明，例如 `caller.ID("@agent").And(permission.User)`。允许所有调用方用 `caller.Any`。每个或分支都要覆盖调用方，详见[服务协议](../../reference/protocol/services.md)。
- **HTTP 默认由公开或管理会话改为仅本插件页面**（`request.OwnPage`）。管理后台用 `request.WebUI`，匿名入口用 `request.Anyone`，平台认证用 `request.Check(verify)`。独立监听须选择可在无管理会话时通过的条件。详见[请求认证](../../reference/management/access/authentication.md#私有插件路由认证)。
- 账号事件、定时任务和普通 Hook 省略权限字段。管理客户端按[命令策略](../../reference/management/conversations/policies.md#返回字段)分别读取声明树、生效树和覆盖列表。

## 扩展页面

将 HTTP 处理函数返回的 HTML、脚本、样式和图标移到独立目录，在 `plugin.yaml` 中按[页面清单](../../reference/management/components/package-info.md#组件页面加载)声明。删除路由上的页面声明和 Adapter 账号配置专用用途，保留业务数据接口。把 `i18n/*.json` 的 `pages` 键从路由路径改为页面 ID。库模式将页面目录与 `plugin.yaml` 一起嵌入传给 `component.FromFS` 的文件系统。

管理客户端从包列表读取 `entry` 和 `icon`，以 `component_id` 和 `id` 标识页面。重新发布后刷新地址。示例见 [showcase](../../../examples/plugins/showcase/plugin.yaml)。

## 模型与 Agent

下表中的包路径均相对 `github.com/AlonaBot/AlonaBot/`。JSON RPC 的 Schema ID 包含 Go 包路径和类型名，服务提供方与调用方须同步迁移。

| 旧写法 | 新写法 |
| --- | --- |
| `sdk/llm` 的 `AgentTarget`、`MediaPart` | `sdk/ai` 的 `ai.AgentTarget`、`ai.MediaPart` |
| `sdk/llm` 的 `Generate`、`GenerateStream`、`Message`、`Request`、`Response`、`Delta` | 从 `sdk/ai/llm` 导入，保留原名 |
| `llm.Decide`、`llm.Embed`、`llm.Rerank` | `sdk/ai/decide` 的 `decide.Ask`、`sdk/ai/embed` 的 `embed.Text`、`sdk/ai/rerank` 的 `rerank.Documents`。各包使用 `Request`、`Response`、`Service`、`ServiceName` |
| `llm.Transcribe`、`llm.Synthesize` | 从 `sdk/ai/speech` 导入 `speech.Transcribe`、`speech.Synthesize` 和各自带前缀的请求、响应与服务声明 |
| `@agent/llm.*`、配置中的 `@agent/llm.models` | `@agent/ai.*`、`@agent/ai.models`，详见[服务目标](../../reference/agent/README.md#sdk-包与服务目标) |
| `agent.RunTurn`、`agent.GetTurn`、`agent.Turn` | `sdk/agent/turn` 的 `turn.Run`、`turn.Get`、`turn.Handle` |
| `agent.TurnRequest`、`TurnReference`、`TurnSubmission`、`TurnAddition`、`TurnStatus`、`TurnResult`、`TurnEvent`、`TurnDelivery` | `turn.Request`、`Reference`、`Submission`、`Addition`、`Status`、`Result`、`Event`、`Delivery`。`agent.SteerReceipt` 移到 `turn.SteerReceipt` |
| `hook.BeforeCompact`、`hook.AfterCompact` | `sdk/agent/hook/compact` 的 `compact.Before`、`compact.After`。`Input`、`Patch`、`Outcome`、`Trigger`、`Mode`、`Record`、`Focus` 和常量去掉 `Compact` 前缀 |
| `hook.RunPatch.Request` 传完整请求 | 传 `*hook.RunRequestPatch`，仅设置需要替换的字段，见[补丁与错误处理](../../reference/agent/hooks.md#补丁与错误处理) |

`agent.turn.*` 服务名保持不变。`status, err := handle.Events(ctx, onEvent)` 和 `status, err := handle.Cancel(ctx)` 都返回状态。结果从轮次结束起计时，保留期内可重复读取。删除 `pending_delivery` 和 `consumed`。独立 `agent.Run` 默认使用开放给 Agent 的工具。

删除 `sdk/agent/goal` 和 `hook.Meta.GoalID`。`RewriteResponse`、`RewriteStream`、`BeforeToolCall` 和 `AfterToolCall` 沿用原登记方式。`ResponseInput.Response` 使用 `sdk/ai/llm.Response`。`ToolCallPatch` 新增 `Block`、`Reason` 和 `Terminate`，详见[工具调用前后](../../reference/agent/hooks.md#工具调用前后)。

## 登记与发送

| 旧写法 | 新写法 |
| --- | --- |
| `task.Task[T]`、`button.Button[T]` | `task.New[T]`、`button.New[T]`，定时表达式选项可声明为 `task.CronOption` |
| `send.Send`、`send.SendText` | `send.To`、`send.Text`。回调上的 `Send`、`SendText` 保留 |
| `send.GetMessageFormats`、`ctx.GetMessageFormats`、`message.MessageFormat` | `send.MessageFormats`、`ctx.MessageFormats`、`message.Format` |
| `permission.PermissionName`、`sdk.Error` | `permission.Named`、`errcode.Error` |
| `sdk.AvailabilityContext`、`sdk.VisibilityContext`、`sdk.VisibilityCheck` | 两类检查都使用 `sdk.Check`，签名为 `func(*sdk.CheckContext) (bool, error)` |
| `sdk.BeforeSendContext`、`sdk.AfterSendContext` | `sdk.SendContext` |
| `tool.Invoke` 返回的 `json.RawMessage` | `tool.Result` 的 `Content` 字段，发送回执见 `Deliveries`，工具成功后请求结束本轮的标记见 `Terminate` |

根包的 Builder 具体类型改为私有，删除 `sdk.Builder`、`sdk.RouteBuilder`、`sdk.Router`、`sdk.Scope`。保留链式调用，局部变量用 `:=` 推断类型，登记函数按需接收 `*sdk.Plugin` 或 `*sdk.SubPlugin`。

## 平台与 Adapter

| 旧写法 | 新写法 |
| --- | --- |
| `sdk.AdapterClient`、`AdapterDiscovery`、`AdapterAction`、`AdapterMessage`、`AdapterEvent` | `sdk/platform` 的 `platform.Client`、`Catalog`、`Action`、`Message`、`Event`。通过 `ctx.Adapter()` 或 `ctx.AdapterFor(target)` 取得客户端 |
| `action.Caller`、`adapter.ActionResult` | `adapter.Caller`、`action.Result` |
| `action.Scope`、`ScopeChat`、`ScopeAccount` | `adapter.ActionScope`、`ActionScopeChat`、`ActionScopeAccount` |
| `command.SetMenu`、`GetMenu`、`DeleteMenu`、`MenuStatus`、`SyncMenu` | `sdk/command/menu` 的 `menu.Set`、`Get`、`Delete`、`Status`、`Sync`。查询命令目录仍用 `command.List` |
| `command.Menu`、`adapter.CommandMenu`、`command.MenuScopeType` | `menu.Spec`、`menu.ScopeType`。`Scope`、`Mode`、`State`、`Position` 移入 `menu`，作用域常量去掉 `Menu` 前缀 |
| `command.Item`、`adapter.CommandMenuEntry`、`adapter.CommandMenuItem` | 单语言用 `menu.Item`，按语言保存说明的同步列表用 `menu.LocalizedItem` |
| `adapter.CommandMenuScope`、`CommandMenuConfig`、`CommandMenuController`、`CommandSynchronizer` | `menu.Scope`、`menu.Config`、`menu.Controller`、`menu.Synchronizer` |
| `message.Define`、`Definition`、`NewCodec`、`Codec`、`CodecBinding`、`Registration`、`NativeBinding`、`IndexedSegment` | 从 `sdk/adapter/format` 导入同名声明，用 `format.Registration` 保存登记项 |
| `builder.Run()` | `adapter.Run(builder)` |

`adapter.Bind` 的分发状态和 `FreezeDescriptor` 由 SDK 管理。`ReadPlatformFile` 返回 `(data []byte, next uint64, eof bool, err error)`，成功时 `next` 为 `offset + uint64(len(data))`。

删除 `sdk.AdapterConfig` 的公开声明，组件配置仍通过 `PluginConfig()` 方法识别。删除 `llm.SchemaIn`、`SchemaOut`、`SchemaVersion`、`validate.NeedsSendPreparation`、`gormdb.ErrNoDatabase`、`rpc.CapabilityDiscover`、`contracts/pluginindex` 和 `manifest` 中的 `AdapterDependencies`、`AdapterDependency`、`ExtensionRequirement`、`ActionRequirement`。受管数据库未配置时用 `sqlitedb.ErrNoDatabase` 判断。
