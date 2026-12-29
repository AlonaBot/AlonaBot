# 管理认证

本页说明管理请求的认证方式、浏览器登录会话、管理令牌的保存、领取、初始化与轮换，以及私有插件路由的认证，面向管理客户端作者与部署 Core 的运维者。
更新时机：认证方式、会话期限、令牌生命周期或首次领取规则变化时。

## 请求认证

CLI 发送 `Authorization: Bearer <管理 token>`；浏览器使用管理 Cookie，GET/HEAD 之外再带受控 `Origin` 与 `X-Alonabot-CSRF`。

## 登录与会话

`POST /api/auth/login` 接收 `{"token":"…","remember":true}`，要求受控 Origin 和 JSON token，返回 `{"csrf_token":"…"}` 并设置管理 Cookie：`remember` 为真时会话 30 天且 Cookie 持久，省略或为假时会话 8 小时、Cookie 随浏览器关闭失效。

刷新后用 `GET /api/auth/session` 恢复 CSRF，`POST /api/auth/logout` 撤销会话。登录和确认保留持久 token 文件。

## 管理令牌

首次启动统一以 0600 权限持久保存 `<data_dir>/admin_token`，仅输出管理地址和文件路径。本机 WebUI 自动展示待确认的 token；复制保存后点击“我已保存”。远程浏览器可显式读取：
```fish
alonabot admin token show --data-dir ./data
```

`show` 直接读取持久凭据，可在 Core 运行时执行。

## 首次领取

首次领取接口 `POST /api/auth/bootstrap` 接受本机直连。`ALONABOT_CONTAINER=1` 时，也接受经 Docker 网桥访问、来源为 `/proc/net/route` 中 IPv4 默认网关的请求。

Host 与 Origin 仍须匹配 `base_url` 的本机地址；带 `Forwarded`、`X-Forwarded-*` 或 `X-Real-IP` 的请求会被拒绝。确认后接口停止返回令牌。

先保持宿主端口绑定 `127.0.0.1`，在本机完成首次令牌确认后，再绑定到 `0.0.0.0` 或其他非回环地址。Docker 的 `userland-proxy` 可能让局域网请求也显示为网关来源；确认前，能访问该端口的人可能领取令牌并取得完整管理权限。容器内的监听规则见[HTTP 入口与路由](http-entry.md#容器内的监听)。

## 令牌初始化与轮换

启动前可运行 `alonabot admin token init --data-dir ./data`。凭据文件遗失时显式执行 `admin token reset`，旧凭据与会话随之失效，新代次重新待确认；init/reset 输出文件位置，无需 TTY，均须先停止 Core。

Core 运行且持有当前 token 时，可通过 `POST /api/auth/token/rotate` 在线轮换。响应和持久文件同步更新；旧会话全部撤销，新代次重新待确认。CLI 自动读取更新后的文件。

## 私有插件路由认证

HTTP 默认使用 `request.OwnPage`，要求管理会话有效，且 WebUI 桥写入的唯一 `X-Alonabot-Page-Component` 与目标组件 ID 一致。`request.WebUI` 接受所有已登录管理会话，包括扩展页面。管理 Cookie 的非 GET/HEAD 请求还需受控 Origin 和 `X-Alonabot-CSRF`。Core 认证失败时返回 401 并设置 `X-Alonabot-Auth-Failure: 1`，登录有效但来源组件不符时返回 403，不带该标记。插件自己的 401 保留原状态且没有该标记。

Core 在唤醒前对整棵树求值。明确拒绝时直接返回，通过时跳过回调，只有未定时才由 SDK 执行 `request.Check`。唤醒后按实际路由重新判断。只有依赖管理身份通过的请求才获得 `AdminGrant`。例如 `OwnPage.Or(Check)` 通过本页身份时有凭证，单靠回调通过时没有。`WebUI.And(Check)` 要求两项都通过。
