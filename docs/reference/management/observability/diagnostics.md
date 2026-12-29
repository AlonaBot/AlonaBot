# 诊断包

本页说明如何导出诊断包、包中有哪些内容以及脱敏规则，面向排查故障与提交 issue 的管理员。
更新时机：诊断包内容、导出方式或脱敏规则变化时。

```fish
alonabot diagnose --data-dir ./data --since 24h -o diagnose.zip
```

## 内容与选项

诊断包是一个 ZIP，缺省包含近 24 小时的日志、当前设置与生效配置，以及组件和环境信息。

| 命令行 | 请求字段 | 缺省值 | 作用 |
| --- | --- | --- | --- |
| `--since` | `since` | `24h` | 收集多久以内的日志 |
| `--no-logs` | `logs` | `true` | 是否包含日志 |
| `--no-settings` | `settings` | `true` | 是否包含设置与配置 |
| `--no-components` | `components` | `true` | 是否包含组件与环境信息 |
| `--no-redact` | `redact` | `true` | 是否脱敏 |
| `-o`、`--output` | 无 | 当前目录的 `alonabot-diagnostics-<UTC 时间>.zip` | 输出文件 |

日志、设置和组件三组至少保留一组。

管理端点为 `POST /api/v1/diagnostics`，请求体使用上表的字段，返回不缓存的 ZIP。

## 脱敏

**提交 issue 前请先检查诊断包：日志可能包含聊天内容。**

- 缺省遮盖秘密。读取不到 Adapter 的实例表单时，遮盖该组实例配置的全部值，只保留结构和完整的 `${环境变量}` 写法。
- `--no-redact` 会导出明文凭证。

## 在线与离线

命令先连接运行中的 Core，使用 `<data_dir>/admin_token` 认证，直连本机的监听地址并沿用 `base_url` 的 Host。连接地址可用 `--admin-url` 覆盖。

连接被拒绝时改为离线导出，只读取数据目录，不修改其中的文件。离线导出要求没有 Core 占用该目录的 `core.lock`。
