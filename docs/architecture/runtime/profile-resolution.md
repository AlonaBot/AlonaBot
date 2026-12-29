# 配置文件解析

本页说明一次调用怎样选出配置文件（Profile）、哪些模块读取它，以及修改后怎样通知组件，面向修改 [`internal/core/profile`](../../../internal/core/profile) 或使用它的模块的贡献者。
更新时机：选择规则、读取方、可由组件调用的服务、锁顺序或覆盖的下发方式变化时。

管理端点见[配置文件与会话访问](../../reference/management/conversations/profiles.md)。

## 选择与读取

一个会话使用哪个配置文件，依次看会话指派、实例指派，都没有时使用 `default`。

读取时先建立快照，再从内存中取值：

- `profile.Reader` 供运行中的调用使用，每次操作读取一份新快照，所以管理员的修改从下一次操作开始生效。
- `profile.Service` 持有一份快照。管理操作用它读取和修改，写入后刷新自己的快照。
- `profile.WithView` 让一次组件派发的准入检查和消息过滤使用同一份结果，避免两步之间配置发生变化。

## 谁读取配置文件

`internal/core/app` 把同一个 `profile.Reader` 交给下列模块：

| 模块 | 读取的内容 |
| --- | --- |
| `router` | 组件开关、命令前缀、用于消息过滤的配置 |
| `tool` | 组件开关与工具策略 |
| `message` | 回复设置 |
| `component/slots` | 组件启动时需要的字段覆盖 |

会话访问由 `policy` 检查。它在同一次读取中取得会话指派和访问名单，事件派发、命令、发送、菜单和工具确认都使用这项检查。全局拒绝名单先于配置文件检查。

### 命令前缀与平台设置

命令前缀和回复设置可以在配置文件中逐项覆盖，没有覆盖的项目使用 `default` 的当前值。`false`、`0` 和空字符串都是有效的覆盖值。

派发命令时按完整会话选择配置文件。平台菜单没有话题这一级，按聊天选择。

## 一次调用中的配置文件

`router.Invocation` 保存这次调用选定的配置文件和根调用，并传给它产生的 Handler、Service、Hook、定时任务和延续。

根调用在所有派生调用和延续结束后才算结束。`AfterFinished` 登记的函数在此时执行，用于等调用完全结束后再重载组件。

## 回复修饰

回复修饰是 Core 给命令反馈添加的提及、引用和前缀。

- **只修饰第一条命令反馈。** 同一个根调用中的消息共用一次机会。只请求合并转发的正文不占用它。
- **编辑时保留修饰。** Core 记录平台实际接受的前缀和提及，编辑同一条消息时重新加上。
- **按 Session 记录。** 组件 Session 结束时删除它的记录，晚到的回执不再写入。

记录保存在 `runtime/reply.sqlite`，Core 每次启动时重建。

## 修改配置文件

所有写入都由 [`profile/edit`](../../../internal/core/profile/edit) 完成，有两个入口：

| 入口 | 使用者 | 锁被占用时 |
| --- | --- | --- |
| 管理接口 | WebUI 与 `alonabot profile` | 等待 |
| `core.profile.*` 固定服务 | 组件 | 立即返回 `FAILED_PRECONDITION` |

两个入口使用相同的锁，依次为组件目录锁、实例锁和组件锁。组件的请求不等待，因为持有锁的操作可能正在等这个组件结束调用，互相等待会造成死锁。

固定服务由 [`internal/api/profiles`](../../../internal/api/profiles) 登记：

| 服务 | 作用 | 要求 |
| --- | --- | --- |
| `core.profile.list` | 列出全部配置文件 | 无 |
| `core.profile.current` | 查询当前会话的配置文件 | 当前调用有默认会话 |
| `core.profile.assign` | 为当前会话指派配置文件 | 管理员触发的调用 |
| `core.profile.set` | 修改自己的字段 | 管理员触发的调用 |
| `core.profile.set_agent` | 切换当前配置文件的 Agent 开关 | Agent 对应的管理员命令 |
| `core.profile.check_agent` | 查询会话是否启用 Agent | Agent 自己的调用 |
| `core.profile.replace_field` | 替换全部配置中对旧值的引用 | 管理页面的凭证 |

会话和操作者来自 Core 保存的父调用，组件不能自己指定。

`core.profile.set` 在当前配置文件为 `default` 时写入 Pending，等根调用结束后再重载组件。其他配置文件直接保存覆盖并通知组件。

## 把覆盖下发给组件

组件持有自己在全部配置文件中的字段覆盖：

1. 启动时，`BootstrapProfiles` 按将要运行的代次的 Schema 筛选覆盖，随启动参数发送。
2. 修改后，`slots.Controller.NotifyProfileOverrides` 重新读取，把完整集合发给在线的组件并等待确认。
3. 通知失败时关闭组件的 Session，并返回错误，避免组件继续使用旧配置。由这个组件自己的请求触发时，先发送响应再关闭。

已停止或休眠的组件在下次启动时收到最新覆盖。使用代码配置的组件和没有 Schema 的组件收到空集合。

SDK 把覆盖与基础配置一起替换。组件可以读取三种内容：

| 读取方式 | 内容 |
| --- | --- |
| `c.Config()` | 这次调用生效的配置，调用期间不变 |
| `p.Config()`、`s.Config()` | 基础配置，不含覆盖 |
| `config.ProfileOverrides(ctx)` | 全部配置文件的覆盖，返回副本 |

官方 Agent 用第三种方式查找各配置文件引用了哪些人格。
