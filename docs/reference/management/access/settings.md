# Core 设置

本页说明 `core_config.json` 的位置、各设置的说明页、校正与写回规则、生效时机和命令行覆盖，面向部署 Core 的运维者与维护设置代码的贡献者。
更新时机：设置文件的读取、校正、写回规则、命令行覆盖或命令拒绝提示变化时。

Core 的设置都保存在 `<data_dir>/core_config.json` 这一个 JSON 对象中。文件不存在时，Core 以 0600 权限写入缺省内容。全部键与缺省值见 [`internal/core/settings`](../../../../internal/core/settings)。

## 设置说明在哪里

| 设置 | 说明 |
| --- | --- |
| `listen`、`base_url`、`trusted_proxies` | [HTTP 入口与路由](http-entry.md) |
| `proxy` | [出站代理](outbound-proxy.md) |
| `render` | [渲染服务](render.md) |
| `direct_secret_reveal` | [查看已保存的秘密](secrets.md) |
| `admins` | [Core 管理员](../api.md#core-管理员) |
| `github_api_base`、`github_download_prefix`、`github_token` | [GitHub 访问](#github-访问)与[组件下载镜像](../components/mirrors.md) |
| `go_download_base`、`goproxy` | [Go 下载与模块代理](../components/source-build.md#go-下载与模块代理) |
| `command_prefixes` | [命令前缀](#命令前缀) |
| `reply.command_denied` | [命令拒绝提示](#命令拒绝提示) |
| `default_locale` | 缺省语言，用 `GET`/`PUT /api/v1/core/default-locale` 读写 |
| `adapters` | [Adapter 实例](../conversations/adapter-instances.md#实例配置) |
| `sleep` | [插件休眠](../conversations/hibernation.md) |
| `log.level`、`log.sources`、`log.message_content` | [日志](../observability/logs.md) |
| `log` 下的采集开关与保留天数 | [Agent 执行记录](../observability/executions.md#采集开关) |

管理令牌不在这个文件中，见[管理认证](authentication.md)。超时、缓冲等内部参数见[调优参数](tuning.md)。

## 读取与校正

Core 启动时先取得 `core.lock`，再读取设置文件。

| 文件内容 | Core 的处理 |
| --- | --- |
| 不是合法的 JSON 对象，或有重复键 | 拒绝启动，以 usage 退出码报告键路径与行列号 |
| `github_api_base` 或 `github_download_prefix` 不是有效的 HTTPS 地址 | 拒绝启动，报告键路径与行列号 |
| 其他值的类型或取值错误 | 照常启动，按配置 schema 校正该值，记录路径与原因 |
| 不认识的键 | 忽略，原文保留 |

校正只影响运行中的设置，不改写文件。

- **查看校正记录**：`GET /api/v1/core/settings/corrections`。
- **把清理结果写回文件**：`POST /api/v1/core/settings/prune`，同时删除不认识的键。

插件配置与 Adapter 实例配置各有自己的校正，见[组件配置更新](../components/config-updates.md#配置校正与清理)与[Adapter 实例](../conversations/adapter-instances.md#实例配置)。

## 引用环境变量

把整个字符串值写成 `${NAME}`，Core 读取时会换成环境变量的值。`NAME` 由字母、数字与下划线组成，不能以数字开头。

变量不存在时，该值按错误值处理：恢复为缺省值，并留下校正记录。

## 写回文件

管理接口和 CLI 修改设置时，Core 只改动对应的键：

- 其他键的顺序和 `${NAME}` 写法保持不变，新键追加到所在对象末尾。
- 文件以两个空格缩进，以换行结束。
- 内容先校验，再以 0600 权限的临时文件替换原文件，因此写入失败时原文件保持不变。

代码入口为 `(*settings.File).Update`，它编辑的是未展开环境变量的文档。

## 生效时机与命令行覆盖

- **部署运行**：手动编辑文件后，重启 Core 生效。
- **[开发运行](../../../development/local-run.md#开发运行与热部署)**：文件变化后自动刷新设置与开发实例。监听地址等启动时装配的设置仍需重启。

`--listen`、`--log-level` 和 `--log-format` 只在命令行写出时覆盖文件中的设置，并且只对本次运行有效，不改写文件：

```fish
alonabot run --data-dir ./data --listen 127.0.0.1:8080
```

`base_url` 指向本机 http 地址且端口与 `listen` 相同时，它的端口随 `--listen` 一起改变。指向反向代理的 `base_url` 保持不变。

## GitHub 访问

`github_token` 是可选的秘密，缺省为空，支持引用环境变量。它只在读取公开仓库时发送给官方 GitHub API（`https://api.github.com`），其他主机不会收到。镜像地址、管理端点和缓存规则见[组件下载镜像](../components/mirrors.md)。

## 命令前缀

`command_prefixes` 是全局命令前缀。要让某个账号使用不同的前缀，为该实例指定缺省[配置文件](../conversations/profiles.md#配置文件)，再通过 `/api/v1/profiles/{id}/platform` 保存前缀覆盖。

## 命令拒绝提示

用户触发的命令被拒绝时，Core 默认不回复。要告诉用户原因，在 `core_config.json` 中开启：

```json
{"reply": {"command_denied": true}}
```

开启后，用户带前缀输入静态路径命令时，Core 在原会话提示权限不足，或命令、插件已停用。每条消息最多提示一次，但连续触发没有频率限制，**群聊中可能刷屏**。

`GET`/`PUT /api/v1/profiles/{id}/platform` 使用同名字段 `reply.command_denied`：

| Profile | `true` 或 `false` | `null` 或省略 |
| --- | --- | --- |
| 非 `default` | 单独设置 | 跟随 `default` |
| `default` | 修改 `core_config.json` | 保留当前值 |
