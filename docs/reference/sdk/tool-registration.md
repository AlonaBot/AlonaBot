# 工具登记

本页说明工具组装器的登记写法、类型推导与启动检查，面向向 Agent 或其他插件提供工具的插件作者。
更新时机：工具组装器的选项、推导规则或检查变化时。

## 登记写法

工具以短名开始登记，`Handle` 从处理函数推断输入和输出的 Go 类型。工具组装器需要一个处理函数，不能省略或传入无类型的 `nil`。

```go
p.Tool("lookup").Description("Look up a record").Handle(lookupRecord)
```

要向指定插件开放写工具并保留确认策略，可写成：

```go
p.Tool("close_ticket").Description("Close a support ticket").Effect(tool.Write).
    DefaultPolicy(tool.DefaultConfirm).Access(tool.AccessAllowlist, "support-ui").
    Permission(permission.ChatAdmin).Handle(closeTicket)
```

## 可见性判断

工具的 `Visible` 方法接收 `sdk/visible` 的 `Private`、`Group`、`Has`、`FromAdapterIDs`、`Any`、`All`，它们均返回 `sdk.VisibilityCheck`。判断回调使用 `VisibilityContext`，见[按回调选择 Context](callback-contexts.md)。

## 启动检查

工具在启动时检查 `Handle`，缺少或重复调用时会报告工具名。

策略、授权与托管操作见[工具授权与托管操作](tool-authorization.md)。
