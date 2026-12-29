# 管理 API

本页说明管理 API 的基址、错误与操作确认格式，Core 身份、管理员、遥测和生命周期端点，以及官方 WebUI 组件后台路由，并索引各类管理端点所在页面，面向 WebUI、CLI 与其他管理客户端的作者。
更新时机：管理 API 主版本、错误格式、端点归属或 WebUI 后台路由变化时。

使用[Core 设置](access/settings.md)中的受控 `base_url` 与[管理认证](access/authentication.md)。管理接口的路径前缀为 `/api/v1`，认证接口使用 `/api/auth/`。`admin_api_major` 为 3，仅用于检查 WebUI 兼容性，与路径前缀无关。JSON 写请求使用 `Content-Type: application/json`。从 `/api/v2` 迁移时，更新路径前缀，并按[实例端点](conversations/adapter-instances.md#实例端点)调整创建、启停和删除请求。

## 错误与操作确认

管理错误格式为 `{"code":"FAILED_PRECONDITION","safe_message":"…"}`。HTTP 状态码与错误的对应关系如下：

| HTTP | 错误 |
| --- | --- |
| 400 | INVALID_ARGUMENT |
| 403 | PERMISSION_DENIED |
| 404 | NOT_FOUND |
| 409 | ALREADY_EXISTS 或陈旧配置 |
| 412 | FAILED_PRECONDITION 或 GITHUB_TOKEN_INVALID |
| 429 | GITHUB_RATE_LIMITED |
| 501 | UNSUPPORTED |
| 503 | UNAVAILABLE |
| 500 | INTERNAL/其他错误码 |

单仓库 GitHub 发布预览、组件安装和组件更新遇到限流时，`retry_at` 给出 RFC3339 格式的 UTC 恢复时间。携带令牌的 GitHub API 请求收到 401 时，Core 返回 412 与 `GITHUB_TOKEN_INVALID`，保留管理会话，不重试匿名请求。Core 自更新受理后返回 202，后台查询遇到上述错误时，原因写入 `GET /api/v1/core/update/status` 的 `error` 字段。

管理认证错误为纯文本。未知管理路由先认证：无凭据为 401，认证后为 JSON 404。

需确认的操作返回 409 与 `{"affected":["…"]}`：展示全部对象，管理员同意后重发原请求，install 写 `Confirm: true`，动作与实例创建写 `confirm: true`。解析前核对实际状态和 Content-Type。

## 端点索引

| 端点类别 | 页面 |
| --- | --- |
| 登录、会话与令牌 | [管理认证](access/authentication.md) |
| Core 设置校正 | [Core 设置](access/settings.md) |
| 网络代理 | [出站代理](access/outbound-proxy.md) |
| 查看已保存的秘密 | [查看已保存的秘密](access/secrets.md) |
| 渲染服务 | [渲染服务](access/render.md) |
| 组件安装、启停、更新、回退与卸载 | [组件安装](components/installation.md) |
| 源码构建、后台任务、构建环境与 Go 下载 | [源码构建](components/source-build.md) |
| GitHub 令牌、已安装组件批量版本查询、发布预览与归档镜像 | [组件下载镜像](components/mirrors.md) |
| 插件配置的读取、编辑与应用 | [组件配置更新](components/config-updates.md) |
| 更新日志、图标与组件页面 | [包信息与组件页面](components/package-info.md) |
| 组件商店 | [组件商店](components/component-store.md) |
| Adapter 实例与实例配置 | [Adapter 实例](conversations/adapter-instances.md) |
| 配置文件、会话指派与会话访问 | [配置文件与会话访问](conversations/profiles.md) |
| 命令策略与工具策略 | [命令与工具策略](conversations/policies.md) |
| 会话记录与插件数据 | [插件数据](conversations/plugin-data.md) |
| 休眠策略 | [插件休眠](conversations/hibernation.md#查询和调整休眠策略) |
| 日志 | [日志](observability/logs.md) |
| Agent 执行记录 | [Agent 执行记录](observability/executions.md) |
| 用量统计 | [用量统计](observability/usage.md) |
| 实时任务与确认 | [实时任务](observability/tasks.md) |
| 调用追踪 | [追踪查询与实时更新](observability/traces.md) |
| 调试调用与事件注入 | [调试接口](observability/debug.md) |
| 诊断包 | [诊断包](observability/diagnostics.md) |
| WebUI 后台路由 | [WebUI 后台](#webui-后台) |

[HTTP 入口](../../../internal/api/routes.go)按业务注册路由。CLI 与服务端共用 [HTTP 路径和实例请求](../../../internal/shared/httpapi)及[安装请求](../../../internal/core/packages/install.go)。[管理集成测试](../../../tests/e2e/manage_e2e_test.go)通过真实 Core 验证。

## Core 身份与组件

- `GET /api/v1/core`（含 `version`、`listen`、`admin_api_major`、`started_at`）
- `GET /api/v1/packages`

## Core 管理员

- `GET /api/v1/admins` 读取管理员名单。
- 按身份调用 `add` 或 `remove` 修改名单：`POST /api/v1/admins/add` 和 `POST /api/v1/admins/remove` 接收 `{"user":"<adapter_id>:<external_user_id>"}`

## 资源与运行遥测

`GET /api/v1/core/telemetry` 返回宿主机摘要、全局与 Core 进程 CPU%（按整机归一化到 0–100%）、RSS、运行时间、按角色汇总、逐组件进程树指标和历史曲线。`window` 可选 `5m`、`15m` 或 `30m`，默认 `30m`。

首次请求可读取完整窗口。轮询时将上次最后一个点的 `ts` 作为 `since`，例如 `?window=5m&since=2026-12-24T12:00:00Z`。`history` 只返回窗口内严格晚于 `since` 的点，早于窗口的 `since` 会得到完整窗口，无新点时返回 `[]`。其他字段始终取最新快照。窗口无效或 `since` 格式不符合 RFC3339 时返回 400。

遥测响应及历史点的可选 `error` 字段保留采样错误。部分采样失败时仍返回已取得的读数；带 `error` 的总计与曲线点包含未完整采集的指标，缺项以零值占位。目标列表读取失败时保留上一份快照并附错误；取消采样不发布新快照。

## Core 生命周期与自更新

- `GET /api/v1/core/lifecycle` 查询运行形态与能力守卫（仅 CLI 等支持重启接管的启动入口报告 `can_restart: true`）
- `POST /api/v1/core/lifecycle/restart`（空体或 `{}`，返回 202）与 `POST /api/v1/core/lifecycle/shutdown`（`{"confirm":true}`，返回 202）执行优雅重启与停机
- `GET /api/v1/core/update/status` 与 `POST /api/v1/core/update/apply`（可选 `target_version`）执行校验与原子替换自更新（Windows 返回 `can_self_update: false`，apply 返回 412，重启与停机保持可用）
- 与组件管理任务的双向并发冲突返回不含 `affected` 的 409。

目标发行说明中的 `admin_api_major` 超过已启用 WebUI 支持的上限时，更新状态的 `admin_api_major_warning` 会提示[更新 WebUI](components/installation.md#更新不兼容的-webui)。

## WebUI 后台

客户端通过 `Accept-Encoding` 接受 gzip 时，Core 流式压缩 WebUI 的 HTML、JS、CSS、SVG、JSON 等文本资源，并通过 `Vary: Accept-Encoding` 区分缓存。带 `Range` 的请求读取原始字节，条件请求命中时仍返回 304。管理 API、插件页面和组件图标沿用各自的响应方式。

官方 WebUI 组件包含真实后台进程。认证前缀 `/plugins/alonabot-webui-admin` 下有 `/stats?range=24h|7d|30d`、`/users`、`/store`、`/changelog/seen?component=core`。

`PUT /changelog/seen` 仅接收 `{"component":"core","version":"0.1.0"}`，按 SemVer 单调持久化；GET 返回 `{"version":null}` 或版本。仅复制静态 `dist` 时这些后台路由不可用。

Agent 在[组件页面清单](components/package-info.md#组件页面加载)中声明模型、人格、MCP、技能、记忆和任务页面。组件商店路由见[组件商店](components/component-store.md)。
