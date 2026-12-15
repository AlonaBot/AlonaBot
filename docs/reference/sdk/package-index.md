# 按能力选择 SDK 包

本页按功能列出 SDK 根包与各分类包提供的入口，面向查找某项能力所在包的组件作者。
更新时机：新增、改名或删除 SDK 包及其主要入口时。

根包 `sdk` 提供 `Plugin`、`SubPlugin`、`Scope`、`NewPlugin`、`Run`、`RunAdapter`、各 Context、`Rule`、注册 builder 和生命周期方法。按功能导入下面的包，Context 上提供同名的常用方法。

## `sdk/rpc`

`JSON`、`Proto`、`StreamJSON`、`Call`、`Discover`。在插件上用 `RPC` 或 `RPCStream` 登记，见[服务调用与流式传输](../protocol/services.md)。

## `sdk/rule`

`Any`、`ToMe`、`NotCommand`、`FromAdapters`、`FromAdapterIDs`，均返回 `sdk.Rule`，见[消息过滤与 Rule](message-filters.md)。

## `sdk/visible`

`Private`、`Group`、`Has`、`FromAdapterIDs`、`Any`、`All` 均返回 `sdk.VisibilityCheck`，传给工具的 `Visible` 方法。

## `sdk/permission`

`Permission`、`Anyone`、`User`、`Admin`、`ChatAdmin`、`PermissionName`、`Or`、`Names`，见[权限](permissions.md)。

## `sdk/event`

`Type`、标准事件名、`Event[T]`、`MessageFilter`；用于 `On`、`OnAccount`、`PreEvent` 和 `MessageBuilder.Filter`。

标准事件名为 `event.MessageCreated`、`event.MessageEdited`、`event.MessageDeleted`、`event.ButtonClicked`、`event.MemberJoined`、`event.MemberLeft`、`event.ReactionAdded`、`event.BotOnline`、`event.BotOffline`、`event.CommandInvoked`、`event.CommandMenuReady`。

## `sdk/send`

`Send`、`SendText`、`Edit`、`Delete`、`GetMessageFormats`、`Options`，见[按目标查询与预检出站消息](../message/outbound-messages.md#包级发送与-context-发送)。Context 提供 `c.GetMessageFormats(sid)`、`c.GetSegments[message.ForwardSegment]()` 和 `c.GetSegments[message.ReferenceSegment]()`。

## `sdk/i18n`

包级 `T(ctx, key, args...)` 沿 Core 默认语言和 `en-US` 回退；Handler 用 `c.T` 优先按 Actor 语言翻译。

## `sdk/component`

`DataDir(ctx)`、`PackageDir(ctx)`，见[普通 Go 构建的组件资源](component-resources.md#运行时读取组件目录)。

## `sdk/config`

`ProfileOverrides(ctx)`，读取当前覆盖的深拷贝。配置变更回调见[运行中的配置变更](config-changes.md)。

## `sdk/errcode`

自有入口可用 `errcode.Unsupported.New(...)` 返回不支持错误。
