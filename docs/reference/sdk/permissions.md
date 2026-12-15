# 权限

本页说明 `sdk/permission` 的权限集合语义与子插件缺省权限的继承规则，面向为路由设置权限的插件作者。
更新时机：权限集合语义或缺省权限继承规则变化时。

## 权限集合

`sdk/permission` 提供 `Permission`、`Anyone`、`User`、`Admin`、`ChatAdmin`、`PermissionName`；`Or` 合并权限，`Names` 返回副本。

权限集合为空时无需 Actor 权限，非空时匹配其中任意一个名称。`Anyone` 是空集合，`permission.Anyone.Or(permission.Admin)` 合并后只包含管理员权限。

## 子插件的缺省权限

`SubPlugin.Permission` 为命令、文本匹配、Raw 和按钮设置缺省权限，这些路由的延续也遵循相同规则。SDK 在收集登记时读取最终设置，设置缺省权限与登记回调的先后顺序不影响结果。路由显式设置的权限优先。路径命令还可在 `CommandGroup` 上设置权限，嵌套命令组取最近的显式组权限。

```go
sub := p.Sub("notes").Permission(permission.Admin)
sub.OnButton(clear).Handle(clearNotes)
sub.OnButton(help).Permission(permission.Anyone).Handle(showHelp)
```

Core 按点击者的权限准入。示例中只有管理员能点击 `clear`，`help` 显式允许所有点击者。要允许所有点击者，显式设置 `.Permission(permission.Anyone)`，延续按钮同理。子插件没有设置缺省权限时，省略按钮权限仍允许所有点击者。

## 不按 Actor 准入的路由

会话事件和 Service 使用自身声明的权限，账号事件和定时任务没有 Actor 权限要求。PreEvent、BeforeSend 和 AfterSend 的登记描述会携带子插件缺省权限，Core 执行这些 Hook 时不据此准入。
