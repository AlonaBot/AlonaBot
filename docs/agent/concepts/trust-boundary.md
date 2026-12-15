# 信任边界

- **插件是受信代码**：它和 Core 以同一个系统用户运行，能做这个用户能做的任何事。进程隔离只用来限制故障，不是安全沙箱，所以只安装信任的组件。
- **插件页面不受信**：插件的 HTTP 响应被强制加上沙箱 CSP，Core 会清除插件设置的 Cookie，转发前去掉管理凭据。
- **平台用户不受信**：身份和权限只来自 Adapter 的可信元数据与 Core 设置。
- **管理入口**：管理 API 只在 `base_url` 的主机名下提供，使用管理 token、Cookie 加 CSRF；监听非回环地址时，`base_url` 必须是 https，或者配置可信反向代理。见[管理认证](../../reference/management/access/authentication.md)与[HTTP 入口与路由](../../reference/management/access/settings.md#监听与-host)。
