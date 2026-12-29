# 诊断包

本页说明如何导出诊断包、包中有哪些内容以及脱敏规则，面向维护诊断功能的贡献者与管理客户端作者。
更新时机：诊断包内容、导出方式或脱敏规则变化时。

## 内容与选项

`POST /api/v1/diagnostics` 返回不缓存的 ZIP。请求字段：

| 字段 | 缺省值 | 作用 |
| --- | --- | --- |
| `since` | `24h` | 收集多久以内的日志 |
| `logs` | `true` | 是否包含日志 |
| `settings` | `true` | 是否包含当前设置与生效配置 |
| `components` | `true` | 是否包含组件与环境信息 |
| `redact` | `true` | 是否脱敏 |

日志、设置和组件三组至少保留一组。命令行的 `alonabot diagnose` 使用同样的选项，见 [CLI 参考](https://alonabot.github.io/docs/reference/cli#alonabot-diagnose)。

## 脱敏

- 缺省遮盖秘密。读取不到 Adapter 的实例表单时，遮盖该组实例配置的全部值，只保留结构和完整的 `${环境变量}` 写法。
- `redact` 为 `false` 时导出明文凭证。
- 脱敏不处理日志中的聊天内容。

## 在线与离线

命令先连接运行中的 Core，使用 `<data_dir>/admin_token` 认证，直连本机的监听地址并沿用 `base_url` 的 Host。连接地址可用 `--admin-url` 覆盖。

连接被拒绝时改为离线导出，只读取数据目录，不修改其中的文件。离线导出要求没有 Core 占用该目录的 `core.lock`。
