# 定时任务登记

本页说明静态与动态定时任务的登记入口、触发器选项和回调 Context，面向编写定时任务的插件作者。
更新时机：任务组装器、触发器选项或 `TaskContext` 变化时。

## 静态任务

静态任务的 `Every` 返回 `*sdk.IntervalBuilder`，`Cron` 返回 `*sdk.CronBuilder`。需要时区时，用 `p.Cron(id, expr).Timezone(zone)`。

## 动态任务

动态任务用 `task.Task[T]` 声明，通过 `p.OnTask(t).Handle(fn)` 登记；需要时区时直接写 `job.Cron(ctx, expr, args, task.Timezone(zone))`。

## 触发器选项与载荷

`task.Key(key)` 仍可用于任一种触发器。

用 `Every`、`Cron` 或 `p.OnTask(task)` 登记任务，通过 `TaskContext.Event()` 读取调度载荷。
