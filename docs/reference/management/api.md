# 管理 API

本页说明管理 API 的请求约定、错误与确认格式，索引各类端点所在的页面，并说明 Core 自身的端点和 WebUI 后台路由，面向 WebUI、命令行与其他管理客户端的作者。
更新时机：管理 API 主版本、错误格式、端点归属、Core 端点或 WebUI 后台路由变化时。

## 请求约定

- 管理端点的路径前缀为 `/api/v1`，认证端点为 `/api/auth/`。
- 地址使用 [Core 设置](access/settings.md)中的 `base_url`，并带上[管理认证](access/authentication.md)。
- JSON 写请求使用 `Content-Type: application/json`。未知字段和多余的内容会被拒绝，返回 400。
- 未认证的请求返回纯文本 401，未知的管理路由在认证后返回 JSON 404。

`admin_api_major` 为 3，只用于检查 WebUI 的兼容性，与路径前缀无关。从 `/api/v2` 迁移时，更新路径前缀，并按[实例端点](conversations/adapter-instances.md#实例端点)调整创建、启停和删除请求。

## 错误与操作确认

错误格式：

```json
{"code":"FAILED_PRECONDITION","safe_message":"…"}
```

| HTTP | `code` 或原因 |
| --- | --- |
| 400 | `INVALID_ARGUMENT` |
| 403 | `PERMISSION_DENIED` |
| 404 | `NOT_FOUND` |
| 409 | `ALREADY_EXISTS`、配置基线已过期、与正在进行的管理操作冲突，或需要确认 |
| 412 | `FAILED_PRECONDITION`、`NEEDS_MANUAL_MIGRATION` 或 `GITHUB_TOKEN_INVALID` |
| 429 | `GITHUB_RATE_LIMITED`，附带恢复时间 `retry_at` |
| 501 | `UNSUPPORTED` |
| 503 | `UNAVAILABLE`，或 Core 正在停机 |
| 500 | `INTERNAL` 与其他错误码 |

解析响应前，先检查实际的状态码和 `Content-Type`。

### 需要确认

影响其他对象的操作返回 409 与 `{"affected":["…"]}`。向管理员展示全部对象，同意后重发原请求并带上确认：安装请求写 `Confirm: true`，其他操作写 `confirm: true`。

没有 `affected` 的 409 是冲突，重发确认不能解决。

### 部分完成

配置文件的写入已经保存、但刷新运行状态失败时，错误响应带有 `"committed": true` 和 `result`，不需要重新提交。

### GitHub 错误

查询发布、安装和更新组件时可能返回 `GITHUB_RATE_LIMITED` 或 `GITHUB_TOKEN_INVALID`。后者表示 GitHub 拒绝了配置的令牌，管理会话不受影响，Core 也不会改用匿名请求重试。规则见[组件下载镜像](components/mirrors.md#github-限流与令牌失效)。

## 端点索引

| 端点类别 | 页面 |
| --- | --- |
| **访问与设置** | |
| 登录、会话与令牌 | [管理认证](access/authentication.md) |
| Core 设置校正与缺省语言 | [Core 设置](access/settings.md) |
| 网络代理 | [出站代理](access/outbound-proxy.md) |
| 查看已保存的秘密 | [查看已保存的秘密](access/secrets.md) |
| 渲染服务 | [渲染服务](access/render.md) |
| **组件** | |
| 安装、启停、更新、回退与卸载 | [组件安装](components/installation.md) |
| 源码构建、后台任务、构建环境与 Go 下载 | [源码构建](components/source-build.md) |
| GitHub 设置与最新版本查询 | [组件下载镜像](components/mirrors.md) |
| 配置的读取、编辑、应用与候选项 | [组件配置更新](components/config-updates.md) |
| 更新日志、图标与组件页面 | [包信息与组件页面](components/package-info.md) |
| 组件商店 | [组件商店](components/component-store.md) |
| **会话与策略** | |
| Adapter 实例与插件可访问的实例 | [Adapter 实例](conversations/adapter-instances.md) |
| 配置文件、会话访问、全局拒绝与聊天目录 | [配置文件与会话访问](conversations/profiles.md) |
| 命令策略、命令名与工具策略 | [命令与工具策略](conversations/policies.md) |
| 会话记录与插件数据 | [插件数据](conversations/plugin-data.md) |
| 休眠策略、休眠与唤醒 | [插件休眠](conversations/hibernation.md#查询和调整休眠策略) |
| **观测** | |
| 日志 | [日志](observability/logs.md) |
| Agent 执行记录 | [Agent 执行记录](observability/executions.md) |
| 用量统计 | [用量统计](observability/usage.md) |
| 实时任务与确认 | [实时任务](observability/tasks.md) |
| 调用追踪 | [追踪查询与实时更新](observability/traces.md) |
| 调试调用与事件注入 | [调试接口](observability/debug.md) |
| 诊断包 | [诊断包](observability/diagnostics.md) |
| **本页** | |
| 存储占用与在线清理 | [存储管理](#存储管理) |
| Core 信息、管理员、定时任务、遥测与生命周期 | [Core 信息](#core-信息)及以下各节 |

路由在 [`internal/api/routes.go`](../../../internal/api/routes.go) 中按业务注册，命令行与服务端共用 [HTTP 路径和实例请求](../../../internal/shared/httpapi)及[安装请求](../../../internal/core/packages/install.go)。[管理集成测试](../../../tests/e2e/manage_e2e_test.go)通过真实的 Core 验证这些端点。

## Core 信息

`GET /api/v1/core` 返回 `version`、`listen`、`admin_api_major` 和 `started_at`。

## 存储管理

| 端点 | 作用 |
| --- | --- |
| `GET /api/v1/core/storage` | 按登记顺序返回 `items`，响应禁止缓存 |
| `DELETE /api/v1/core/storage/{id}` | 清理一个存储桶，请求体为空。成功返回 `id` 和已释放的 `freed_bytes` |

每项包含 `id`、占用字节数 `bytes` 与是否提供清理操作的 `clearable`。`busy` 只在查询时忙碌的情况下返回，实际准入以清理请求为准。

| `id` | 占用与附加字段 | 清理范围 |
| --- | --- | --- |
| `logs` | 轮转日志文件，`item_count` 为文件数 | 先切换新卷，再删除旧卷并同步日志索引。近期日志缓冲和调用追踪保留 |
| `trace_db` | `trace.sqlite` 和 WAL、SHM 文件，`attributes.enabled` 表示追踪库已打开，`attributes.running` 为库中运行的调用数 | 清除已结束的追踪、相关执行记录、采集缺口和日志索引。保留运行中调用和磁盘日志，后续从现有文件末尾继续索引 |
| `build_cache` | `<data_dir>/cache` 与 `<data_dir>/staging` 合计 | 清理构建缓存和暂存目录，保留 Go 工具链 |

清理未知存储桶返回 404，未启用相应清理操作时返回 412。清理构建缓存与生命周期操作或组件管理工作冲突时返回 409。若已释放部分空间后发生错误，错误体保留 `code`、`safe_message`，并在 `result` 中返回 `id` 和 `freed_bytes`。重新查询占用可确认剩余量。

## Core 管理员

| 端点 | 作用 |
| --- | --- |
| `GET /api/v1/admins` | 读取管理员名单 |
| `POST /api/v1/admins/add` | 添加 |
| `POST /api/v1/admins/remove` | 移除 |

添加与移除接收 `{"user":"<adapter_id>:<external_user_id>"}`，例如 `telegram:12345`。

## 组件的定时任务

| 端点 | 作用 |
| --- | --- |
| `GET /api/v1/plugins/{id}/jobs` | 列出组件的定时任务 |
| `POST /api/v1/plugins/{id}/jobs/{job_id}/pause` | 暂停 |
| `POST /api/v1/plugins/{id}/jobs/{job_id}/resume` | 恢复 |

每项包含 `job_id`、`trigger`、`paused`，以及可能有的 `last_run_at` 和 `next_run_at`。`job_id` 需要百分号编码为一个路径段。组件没有运行时，暂停和恢复返回 404 或 412。

## 资源与运行遥测

`GET /api/v1/core/telemetry` 返回以下内容：

- 宿主机摘要。
- 全局与 Core 进程的 CPU、RSS 和运行时间。CPU 按整机折算为 0～100%。
- 按角色汇总的指标，以及每个组件的进程树指标。
- 历史曲线 `history`。

| 参数 | 说明 |
| --- | --- |
| `window` | 历史曲线的长度：`5m`、`15m` 或 `30m`（缺省） |
| `since` | 只返回晚于该时间的点，RFC3339 格式 |

首次请求读取完整窗口，轮询时把上次最后一个点的 `ts` 作为 `since`，例如 `?window=5m&since=2026-12-24T12:00:00Z`。没有新的点时 `history` 为 `[]`，`since` 早于窗口时返回完整窗口。其他字段始终是最新的快照。

采样失败时，响应和曲线上对应的点带有 `error`：

- 部分失败时仍返回已取得的读数。带 `error` 的总计不完整，缺少的项为 0。
- 读取组件列表失败时，返回上一份快照并附上错误。

## Core 生命周期与自更新

| 端点 | 作用 |
| --- | --- |
| `GET /api/v1/core/lifecycle` | 查询运行环境和可用的操作 |
| `POST /api/v1/core/lifecycle/restart` | 重启，请求体为空或 `{}` |
| `POST /api/v1/core/lifecycle/shutdown` | 停机，必须带 `{"confirm":true}` |
| `GET /api/v1/core/update/status` | 查询自更新的状态 |
| `POST /api/v1/core/update/apply` | 下载、校验并替换 Core，可用 `target_version` 指定版本 |

重启、停机和自更新受理后返回 202，在后台执行。与正在进行的组件管理操作冲突时返回 409，不含 `affected`。

自更新期间的失败原因（包括 GitHub 错误）写入更新状态的 `error`。

### 可用的操作

`GET /api/v1/core/lifecycle` 返回：

| 字段 | 说明 |
| --- | --- |
| `environment` | `native`、`container` 或 `managed`（由 systemd 或 launchd 托管） |
| `executable_path` | Core 可执行文件的路径 |
| `can_restart`、`can_shutdown`、`can_self_update` | 是否可用 |
| `unavailable_reason` | 不能自更新的原因 |

- **重启**只在启动入口支持接管时可用，例如命令行启动的 Core。
- **自更新**在容器、Windows、开发版本、不能重启或程序目录不可写时不可用，此时 `apply` 返回 412。在 Windows 上，重启与停机不受影响。

新版 Core 要求的 `admin_api_major` 超过已启用 WebUI 支持的上限时，更新状态的 `admin_api_major_warning` 会提示[更新 WebUI](components/installation.md#更新不兼容的-webui)。

## WebUI 后台

官方 WebUI 带有后台进程，以下路由使用管理认证，前缀为 `/plugins/alonabot-webui-admin`：

| 路由 | 作用 |
| --- | --- |
| `GET /stats?range=` | 统计，`range` 为 `24h`、`7d` 或 `30d` |
| `/users` | 用户 |
| `/store` | [组件商店](components/component-store.md) |
| `GET /changelog/seen?component=core` | 已读的更新日志版本，没有时为 `{"version":null}` |
| `PUT /changelog/seen` | 记录已读版本，`{"component":"core","version":"0.1.0"}`，只会前进到更高的版本 |

只复制静态的 `dist` 目录时，这些路由不可用。

模型、人格、MCP、技能、记忆和任务页面由 Agent 在[组件页面](components/package-info.md#组件页面加载)中声明。

### 静态资源

客户端接受 gzip 时，Core 压缩 WebUI 的 HTML、JS、CSS、SVG 和 JSON 等文本资源，并返回 `Vary: Accept-Encoding`。带 `Range` 的请求读取未压缩的内容，条件请求命中时仍返回 304。

管理 API、插件页面和组件图标不使用这项压缩。
