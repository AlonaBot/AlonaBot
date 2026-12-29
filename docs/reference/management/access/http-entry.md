# HTTP 入口与路由

本页说明 Core 公开 HTTP 入口的监听与 Host 校验、插件响应头、Adapter 路由、容器内监听和远程访问，面向部署 Core 的运维者与编写 HTTP 路由的组件作者。
更新时机：监听与 Host 规则、插件响应头、代理凭证或容器监听变化时。

Core 只有一个公开 HTTP 入口，管理接口、WebUI、插件路由和平台回调都经过它。

## 监听与 Host

| 设置 | 缺省值 | 用途 |
| --- | --- | --- |
| `listen` | `127.0.0.1:7650` | Core 监听的地址 |
| `base_url` | `http://127.0.0.1:7650` | 用户访问 Core 的地址 |
| `trusted_proxies` | 空 | 可信反向代理的 CIDR 列表 |

### 请求分发

请求 Host 的主机名须与 `base_url` 一致，否则返回 421。通过后按路径分发：

- `/plugins/{id}/...` 转发给该插件当前 Session 的路由。例如 lifecycle 示例的私有页面在 `http://127.0.0.1:7650/plugins/demo/page`。
- 其余路径交给管理接口与 WebUI。

`/media/` 是例外：它按媒体地址中的令牌校验签发时的主机，协议端可以使用另一个容器内地址取件。

### 监听非回环地址

`listen` 不是回环地址时，须满足以下任一条件：

- `base_url` 使用 https。
- `trusted_proxies` 非空，由可信反向代理终止 TLS。
- 符合[容器内的监听](#容器内的监听)。

不满足时，设置文件中的 `listen` 恢复为缺省值并留下校正记录；命令行的 `--listen` 则使 Core 拒绝启动。

## 插件响应头

Core 统一处理 `/plugins/` 下的响应，包括 Core 自己返回的错误响应，插件无法覆盖：

| 响应头 | 处理 |
| --- | --- |
| `Content-Security-Policy` | 固定为 `sandbox allow-scripts allow-forms allow-popups` |
| `X-Content-Type-Options` | 固定为 `nosniff` |
| `Set-Cookie` | 全部清除，含 trailer；以 WARN 记录 Cookie 名称，不记录值 |
| `Access-Control-Allow-*` | 全部清除，含 trailer |
| `Content-Type` | 缺失时补 `application/octet-stream` |

两类响应不同：

- **WebUI 组件**的路由不套用上表，只清除 `Access-Control-Allow-*`，并固定为 `Cache-Control: no-store`。
- **页面静态资源**由 Core 提供，带 `Access-Control-Allow-Origin: *`。

私有插件路由的认证见[管理认证](authentication.md#私有插件路由认证)。

## 转发给组件的请求

插件与 Adapter 的路由使用同一套转发规则。

- **清除外部身份**：移除 `X-Alonabot-*`（含 CSRF 头）、`X-Forwarded-*`、`Forwarded`、`Cookie`、`Authorization` 和 `Proxy-Authorization`，包括重复的头和 trailer。
- **内部代理凭证**：Core 注入凭证，SDK 以恒定时间比较，移除后再进入组件的 Handler。
- **WebSocket**：代理双向转发 Upgrade 连接，连接时长不受普通请求期限限制。路由撤销或 Session 失效时，Core 关闭连接。

### Adapter 回调

Adapter 按[接收平台的回调](https://alonabot.github.io/docs/develop/adapter-http#接收平台的回调)声明路由，对外地址为 `/plugins/<Adapter 包 ID>/...`，例如 OneBot 11 反向 WebSocket。它与插件共用[请求权限规则](authentication.md#私有插件路由认证)，默认私有：

- **完全公开**：显式声明 `.Permission(request.Anyone)`。
- **平台签名校验**：声明 `.Permission(request.Check(verify))`。回调可以读取平台的 `Authorization`、方法、路径、原始查询串和远端地址，不能读取正文。`Decision` 零值表示拒绝，返回 403。

`Bot.Handler` 独立监听时没有管理会话，`OwnPage` 和 `WebUI` 都视为不满足。

## 容器内的监听

官方镜像设置了 `ALONABOT_CONTAINER=1`，此时缺省监听改为 `0.0.0.0:7650`，`base_url` 仍为 `http://127.0.0.1:7650`。显式设置的 `listen` 优先。

**端口只能发布到宿主机的 `127.0.0.1`。** 实际监听非回环地址、`base_url` 为本机 http 地址，且没有配置 `trusted_proxies` 时，Core 启动时输出一条 WARN 提醒这一点。首次领取令牌前的端口绑定要求见[管理认证](authentication.md#首次领取)。

## 远程访问

- **SSH 端口转发**：运行下面的命令，再打开本机地址。
- **HTTPS 反向代理**：按[监听非回环地址](#监听非回环地址)配置 `base_url` 和 `trusted_proxies`。

```fish
ssh -N -L 7650:127.0.0.1:7650 user@host
```
