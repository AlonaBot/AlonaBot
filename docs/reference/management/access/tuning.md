# 调优参数

本页说明启动调优参数的查看与覆盖方式，以及各领域参数的说明位置，面向调整运行限额与期限的运维者和维护者。
更新时机：调优参数的覆盖方式、单位规则或登记位置变化时。

调优参数控制期限、并发和大小上限。它们在启动时读取，修改后需要重启 Core。

## 查看与覆盖

`alonabot tune list` 列出全部参数的名称、单位、缺省值、生效值、约束和来源。用 `--args` 覆盖：

```fish
alonabot tune list
alonabot --args REQUEST_TIMEOUT=2s tune list
alonabot run --data-dir ./data --args REQUEST_TIMEOUT=2s --args ./tuning.txt
```

- `--args` 可以重复，写在子命令前后都有效，后面的覆盖前面的。
- 值可以是逗号分隔的 `NAME=value`，也可以是文件。文件每行一项，忽略空行和 `#` 开头的行。
- 时长使用 Go 的写法，如 `2s`。
- 大小使用 `B`、`KiB`、`MiB` 或 `GiB`，不接受 `MB` 等十进制单位。
- 值不符合约束时报错。`tune list` 与 `run` 使用相同的检查，可以先用前者验证。

`run` 会把最终的覆盖值及其来源写入 WARN 日志。

参数的定义在 [`internal/shared/tune/params.go`](../../../../internal/shared/tune/params.go)。

## 各领域的参数

| 领域 | 说明 |
| --- | --- |
| Session 各阶段的期限 | [Session 与调用](../../protocol/session.md#阶段预算) |
| 休眠与唤醒 | [插件休眠](../conversations/hibernation.md#等待预算与-http-错误) |
| 源码构建 | [源码构建](../components/source-build.md#构建调优与限制) |
| 组件下载 | [组件下载镜像](../components/mirrors.md#下载限制) |
| 延续、存储与任务 | [插件指南](https://alonabot.github.io/docs/tutorial/project) |

## 分页上限

`OPTIONS_PAGE` 是配置候选项每页的数量。聊天目录与追踪查询每页的上限是它的生效值的十倍，请求省略 `limit` 时仍为 50。

## 不能调整的限额

配置文件中单个插件的覆盖，总大小固定不能超过一帧，即 4 MiB。`core.profile.*` 与 `sdk.profile.set_overrides` 使用普通 RPC 的期限与 Session 预算，没有单独的参数。
