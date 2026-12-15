# 登记入口与声明函数

本页列出插件和子插件上各类对象的登记方式、分类包的声明函数与共享登记入口，面向查找登记写法的插件作者。
更新时机：新增或改变登记方法、声明函数或 `sdk.Scope` 时。

## 登记方式

从插件或子插件调用登记方法。泛型参数由声明的静态类型推断，工具的输入和输出由 `Handle` 参数推断。声明仍可保存到变量中。

| 对象 | 登记方式 |
| --- | --- |
| 按钮 | `p.OnButton(action).Handle(fn)` |
| 动态任务 | `p.OnTask(t).Handle(fn)` |
| 订阅 | `p.Subscribe(e).Handle(fn)` |
| RPC | `p.RPC(method).Handle(fn)` |
| 流式 RPC | `p.RPCStream(stream).Handle(fn)` |
| 工具 | `p.Tool(name).Description(text).Handle(fn)` |
| HTTP | `p.HTTP(method, path).Handle(handler)` |
| Adapter HTTP | 在 `RegisterHTTP(routes web.Registrar)` 内用 `routes.HTTP(method, path).Handle(handler)` |
| 配置选项 | `p.ConfigOptions(name, fn)` |
| 修改阶段 | `p.AgentHook(hook.BeforeRun, id).Handle(fn)`，其他阶段依此类推 |
| 响应观察者 | `p.AgentObserver(hook.OnResponse, id).Handle(fn)` |
| 运行后观察者 | `p.AgentObserver(hook.AfterRun, id).Handle(fn)` |
| Goal Checker | `p.AgentHook(goal.Checker, id).Handle(fn)` |

RPC 回调签名见[服务调用与流式传输](../protocol/services.md#普通方法)，Goal Checker 的选项见[Goal 管理与恢复](../agent/goals.md)。

## 声明函数

| 包 | 声明函数 |
| --- | --- |
| `button` | `button.Button[T]` |
| `task` | `task.Task[T]` |
| `action` | `action.Action[P, R]` |
| `event` | `event.Event[T]` |
| `pubsub` | `pubsub.Topic[T]` |
| `permission` | `permission.Platform` |
| `message` | `message.ExtensionFormat[T]` |

## 共享登记入口

`sdk.Scope` 可复用插件和子插件的非泛型登记入口，包括命令、消息、定时、出站 Hook、`HTTP` 和 `ConfigOptions`。传入 SDK 提供的 `*sdk.Plugin` 或 `*sdk.SubPlugin`，自定义登记器使用自己的接口。需要调用泛型方法的辅助函数接收具体的 `*sdk.Plugin` 或 `*sdk.SubPlugin`。Adapter 的 HTTP 回调仍接收 `web.Registrar`。

共享函数按实际所需方法定义小接口或接收明确的数据；生命周期与 HTTP 保持标准 Go 接口。

## 数据库迁移

- SQLite 与 GORM 的 `Migrate`、`Migrations` 从各自的包调用：`sqlitedb`、`gormdb` 用各自的 `Migrations` 登记迁移，SDK 管理执行和账本。
- 通过 `gormdb.Open` 访问受管连接。SDK 在打开连接时回读并核对设置。
- 在 manifest 的 `migration_mode` 中使用 `none`、`self` 或 `versioned`。
