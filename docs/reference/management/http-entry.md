# HTTP 入口与路由

本页说明 Core 唯一公开 HTTP 入口的 Host 校验、插件与 Adapter 路由的转发、响应头处理和容器内的监听，面向部署 Core 与编写 HTTP 路由的组件作者。
更新时机：监听与 Host 规则、插件响应头、代理凭证或容器监听规则变化时。

## 监听与 Host

Core 在 `listen` 地址（缺省 `127.0.0.1:7650`）上提供唯一的公开 HTTP 入口。请求 Host 的主机名须匹配 `base_url`：`/plugins/{id}/...` 转发给该插件当前 Session 的路由，其余路径交给管理处理器；其他 Host 返回 421。

缺省设置下，lifecycle 示例的私有页面地址为 `http://127.0.0.1:7650/plugins/demo/page`。listen 为非 loopback 地址时，`base_url` 必须是 https，或者配置非空的 `trusted_proxies`（由可信反代终止 TLS），设置文件与 `--listen` 都按此校验。

## 插件响应头

插件路由的全部响应（含 Core 的错误响应）统一设置 `Content-Security-Policy: sandbox allow-scripts allow-forms allow-popups` 与 `X-Content-Type-Options: nosniff`，覆盖插件的同名头。

Core 清除插件设置的全部 `Set-Cookie` 和 `Access-Control-Allow-Credentials`（含 trailer），Cookie 只以 WARN 记录名称；缺失 Content-Type 时补 `application/octet-stream`。HTML 页面按此沙箱策略返回。

私有插件路由的认证见[管理认证](authentication.md#私有插件路由认证)。

## Adapter 路由与代理凭证

Adapter 按[独立 Bot 与 Adapter HTTP](../sdk/adapter-http.md#托管-http-路由) 声明路由。Core 在统一端口的 `/plugins/<Adapter 包 ID>/...` 下提供这些路由，例如 OneBot 11 反向 WebSocket。路由规则与插件相同：私有路由需要 Core 会话，非 GET/HEAD 的 Cookie 请求还要验证 CSRF 与 Origin。

`Auth` 的零值要求 Core 会话；使用 `.Auth(web.AuthPlatformToken)` 时，Core 代理保留入站的 `Authorization`，由 Adapter 校验平台凭证并按平台约定响应。插件路由的 `Authorization` 一律被清除。

两者都会清除入站的 Cookie、CSRF、Forwarded 与 X-Forwarded-*，并注入内部代理凭证；SDK 先恒定时间比较该凭证，比较后移除，再进入用户 Handler。

WebSocket Upgrade 由代理双向转发，连接寿命不受普通请求期限限制，路由撤销或 Session 失效时由 Core 关闭。

## 容器内的监听

端口只发布到宿主的 `127.0.0.1`。镜像设置 `ALONABOT_CONTAINER=1` 时，缺省监听为 `0.0.0.0:7650`，`base_url` 仍为 `http://127.0.0.1:7650`；显式 `listen` 优先。该容器例外实际生效时，启动日志输出一次 WARN 提醒宿主本机发布规则。

首次领取令牌前的端口绑定要求见[管理认证](authentication.md#首次领取)。

## 远程管理

远程管理可使用 `ssh -N -L 7650:127.0.0.1:7650 user@host`，再打开本机地址；HTTPS 反代部署按[监听与 Host](#监听与-host) 配置 `base_url` 和 `trusted_proxies`。
