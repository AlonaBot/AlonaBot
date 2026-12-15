# 管理 API

本页说明管理 API 的基址、错误与操作确认格式，以及 Core 身份、管理员、遥测和生命周期端点，并索引各类管理端点所在页面，面向 WebUI、CLI 与其他管理客户端的作者。
更新时机：管理 API 主版本、错误格式或端点归属变化时。

使用[Core 设置](settings.md)中的受控 `base_url` 与[管理认证](authentication.md)。Core API 主版本 2 位于 `/api/v2/`，认证位于 `/api/auth/`。JSON 写请求使用 `Content-Type: application/json`。Core 只注册 v2 管理端点。

## 错误与操作确认

管理错误格式为 `{"code":"FAILED_PRECONDITION","safe_message":"…"}`。HTTP 状态码与错误的对应关系如下：

| HTTP | 错误 |
| --- | --- |
| 400 | INVALID_ARGUMENT |
| 403 | PERMISSION_DENIED |
| 404 | NOT_FOUND |
| 409 | ALREADY_EXISTS 或陈旧配置 |
| 412 | FAILED_PRECONDITION |
| 501 | UNSUPPORTED |
| 503 | UNAVAILABLE |
| 500 | INTERNAL/其他错误码 |

认证错误为纯文本。未知管理路由先认证：无凭据为 401，认证后为 JSON 404。

需确认的操作返回 409 与 `{"affected":["…"]}`：展示全部对象，管理员同意后重发原请求，install 写 `Confirm: true`，动作与实例创建写 `confirm: true`。解析前核对实际状态和 Content-Type。

## 端点索引

| 端点类别 | 页面 |
| --- | --- |
| 登录、会话与令牌 | [管理认证](authentication.md) |
| 组件安装、启停、更新、回退与卸载 | [组件安装](installation.md) |
| 源码构建、后台任务、构建环境与 Go 下载 | [源码构建](source-build.md) |
| GitHub API 与归档镜像 | [组件下载镜像](mirrors.md) |
| 插件配置的读取、编辑与应用 | [组件配置更新](config-updates.md) |
| Core 设置校正 | [Core 设置](settings.md#core-设置的校正) |
| 网络代理 | [出站代理](network-proxy.md) |
| 渲染服务 | [渲染服务设置](render-settings.md) |
| Adapter 实例与实例配置 | [Adapter 实例](adapter-instances.md) |
| 配置文件、会话指派与会话访问 | [配置文件与会话访问](profiles.md) |
| 命令策略 | [命令策略](command-policies.md) |
| 工具策略 | [工具策略](tool-policies.md) |
| 会话记录与插件数据 | [插件数据](plugin-data.md) |
| 休眠策略 | [插件休眠](hibernation.md#查询和调整休眠策略) |
| 日志 | [日志摘要与详情](logs.md) |
| 调用追踪 | [追踪查询与实时更新](traces.md) |
| 消息归档策略 | [消息归档策略](message-history.md) |
| 调试调用与事件注入 | [调试接口](debug.md) |
| 诊断包 | [诊断包](diagnostics.md) |
| 更新日志、图标与组件页面 | [包信息与组件页面](package-info.md) |
| WebUI 后台路由 | [WebUI 后台](webui-backend.md) |
| 组件商店 | [组件商店](component-store.md) |

完整现行路由和请求/响应类型由[管理包](../../../internal/core/manage)维护，[管理集成测试](../../../tests/e2e/manage_e2e_test.go)通过真实 Core 验证。

## Core 身份与组件

- `GET /api/v2/core`（含 `version`、`listen`、`admin_api_major`、`started_at`）
- `GET /api/v2/packages`

## Core 管理员

- `GET /api/v2/admins` 读取管理员名单。
- 按身份调用 `add` 或 `remove` 修改名单：`POST /api/v2/admins/add` 和 `POST /api/v2/admins/remove` 接收 `{"user":"<adapter_id>:<external_user_id>"}`

## 资源与运行遥测

`GET /api/v2/core/telemetry?window=5m|15m|30m`，默认 `30m`；返回宿主机摘要、全局与 Core 进程 CPU%（宿主机归一化 0–100%）/RSS/Uptime、按角色汇总、逐组件进程树指标与内存环形历史，非法窗口返回 400。

遥测响应及历史点的可选 `error` 字段保留采样错误。部分采样失败时仍返回已取得的读数；带 `error` 的总计与曲线点包含未完整采集的指标，缺项以零值占位。目标列表读取失败时保留上一份快照并附错误；取消采样不发布新快照。

## Core 生命周期与自更新

- `GET /api/v2/core/lifecycle` 查询运行形态与能力守卫（仅 CLI 等支持重启接管的启动入口报告 `can_restart: true`）
- `POST /api/v2/core/lifecycle/restart`（空体或 `{}`，返回 202）与 `POST /api/v2/core/lifecycle/shutdown`（`{"confirm":true}`，返回 202）执行优雅重启与停机
- `GET /api/v2/core/update/status` 与 `POST /api/v2/core/update/apply`（可选 `target_version`）执行校验与原子替换自更新（Windows 返回 `can_self_update: false`，apply 返回 412，重启与停机保持可用）
- 与组件管理任务的双向并发冲突返回不含 `affected` 的 409。
