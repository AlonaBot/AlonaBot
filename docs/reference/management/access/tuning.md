# 调优参数

本页说明 `internal/shared/tune` 登记的启动调优参数的查看与覆盖方式及单位规则，面向调整运行限额与期限的运维者和维护者。
更新时机：调优参数的覆盖方式、单位规则或登记位置变化时。

## 查看与覆盖

调优参数在启动时解析；修改后重启生效。[internal/shared/tune/params.go](../../../../internal/shared/tune/params.go) 定义数值。用 `alonabot tune list` 查看完整的当前调优表，包括名称、单位、默认值、生效值、约束与来源；`--args NAME=value` 使用同样的校验：
```fish
alonabot tune list
alonabot --args REQUEST_TIMEOUT=2s tune list
alonabot run --data-dir ./data --args REQUEST_TIMEOUT=2s --args ./tuning.txt
```

`--args` 可重复，放在子命令前后均生效，后出现的覆盖先出现的。直接参数支持逗号分隔的 `KEY=VALUE`；文件每行一项，空行和以 `#` 开头的注释行会被忽略。时长使用 `2s` 等 Go 时长格式；大小使用 `B`、`KiB`、`MiB`、`GiB`，`MB` 等十进制单位会报错。`run` 将最终覆盖值及出处记为 WARN。

## 固定限额

`default` 的前缀与 `reply` 属于 `core_config.json`；配置文件覆盖集合沿用固定 4 MiB 帧上限，`core.profile.*` 与 `sdk.profile.set_overrides` 沿用普通 RPC 的期限与 Session 预算（`internal/shared/tune/params.go`）。

## 分页上限

`OPTIONS_PAGE` 的默认值和范围见 [`internal/shared/tune/params.go`](../../../../internal/shared/tune/params.go)，可用 `alonabot tune list` 查看；聊天目录每页的上限取当前 Core 生效值的十倍，请求的 `limit` 仍缺省为 50。

## 各领域的参数

- 阶段预算：[Session 与调用](../../protocol/session.md#阶段预算)
- 唤醒预算：[插件休眠](../conversations/hibernation.md#等待预算与-http-错误)
- 源码构建：[源码构建](../components/source-build.md#构建调优与限制)
- 下载限制：[组件下载镜像](../components/mirrors.md#下载限制)
- 延续、存储与任务：[插件指南](https://alonabot.github.io/docs/tutorial/project)
