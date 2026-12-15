# 命令菜单同步

本页说明平台命令菜单在 Router、实例 worker、状态库与 Adapter 之间的分工，面向修改命令菜单同步的贡献者。
更新时机：菜单触发来源、worker 职责或菜单状态保存方式变化时。

菜单协议见[命令菜单](../../reference/protocol/builtin-services.md#命令菜单)。

## 刷新触发

`adapter/remote` 通过 `remote.Sink` 在实例启动和离线时通知 Router 启停菜单同步。Router 在 `Attach`、`Detach` 时安排菜单刷新，命令策略变化通过 `CommandsChanged` 触发刷新。管理服务直接调用 Router 注入调试事件和执行菜单请求；消息服务通过同一个 Router 记录发送与编辑回执，调度服务通过它核对调用方 Session。

## 实例 worker 与状态

命令菜单由 `internal/core/router/command_menu*.go` 的实例 worker 串行拥有，负责自动计算、模式切换、手动写入、owner 回收和定向就绪事件。`state/chat` 按 Adapter+account 保存模式、聊天关系和位置，事件游标与关系同事务提交；远端每项成功后立即记账。`remote` 只转发类型化配置和操作，SDK 的实例执行锁跨菜单调用与停止排空，Adapter 只承担平台 Set/Get/Delete。
