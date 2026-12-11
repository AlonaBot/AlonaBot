# 事务回滚丢失取消原因

本页记录这次误报的经过、漏检原因与现行防护，供修复事务与取消相关问题时对照。
更新时机：同类问题再次发生，或防护方式改变时。

## 摘要

Core 在启动回收期间收到 SIGTERM，把事务取消当成故障，记录 CRITICAL 并以退出码 1 结束。

## 发生了什么

在 [CI 的 `TestRelativeDataDir/tcp`](https://github.com/AlonaBot/AlonaBot/actions/runs/46602484765/attempts/1) 中，测试看到组件启动便发出 SIGTERM，此时 Core 仍在回收资源。上下文取消后，`database/sql` 异步回滚，语句只返回了 `sql: transaction has already been committed or rolled back`。见 [#374](https://github.com/AlonaBot/AlonaBot/pull/374)。

## 为什么没拦住

启动流程从错误链识别取消。取消恰好发生在 `database/sql` 检查上下文和检查事务状态之间时，错误链只有 `sql.ErrTxDone`，启动流程因此按故障处理。

## 现在靠什么防住

事务返回 `sql.ErrTxDone` 且上下文已结束时，[`database.Transaction`](../../../internal/core/state/database/transaction.go) 把 `ctx.Err()` 和原错误都留在错误链里。数据库日志此时记 DEBUG。上下文仍有效时，`sql.ErrTxDone` 继续记 CRITICAL。

## 教训

上层靠错误链判断是不是取消，底层库却可能丢掉取消原因。要在还拿得到上下文的那一层补回去。规则见[状态库规范](../standards/state-store.md#core-状态库不写-sql)。
