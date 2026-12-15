# WebUI 后台

本页说明官方 WebUI 组件后台进程提供的认证路由，面向 WebUI 维护者与管理客户端作者。
更新时机：WebUI 后台路由或请求格式变化时。

## 后台路由

官方 WebUI 组件包含真实后台进程。认证前缀 `/plugins/alonabot-webui-admin` 下有 `/stats?range=24h|7d|30d`、`/users`、`/store`、`/changelog/seen?component=core`。

`PUT /changelog/seen` 仅接收 `{"component":"core","version":"0.1.0"}`，按 SemVer 单调持久化；GET 返回 `{"version":null}` 或版本。仅复制静态 `dist` 时这些后台路由不可用。

模型、人格、MCP、技能、记忆和任务页面由 Agent 提供，见其 [HTTP 实现](https://github.com/AlonaBot/alonabot-agent/blob/main/internal/agent/pages.go)。

组件商店路由见[组件商店](component-store.md)。
