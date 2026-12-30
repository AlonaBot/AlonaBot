# 管理认证

本页说明管理请求的认证方式、浏览器会话、管理令牌的首次领取与更换，以及私有插件路由的认证，面向管理客户端作者与维护认证代码的贡献者。
更新时机：认证方式、会话期限、令牌生命周期或首次领取规则变化时。

## 请求认证

| 客户端 | 认证方式 |
| --- | --- |
| 命令行与脚本 | `Authorization: Bearer <管理令牌>` |
| 浏览器 | 管理 Cookie。`GET` 和 `HEAD` 以外的请求还要带与 `base_url` 一致的 `Origin`，以及 `X-Alonabot-CSRF` |

未认证时返回 401，正文为纯文本。

## 浏览器会话

| 端点 | 作用 |
| --- | --- |
| `POST /api/auth/login` | 登录，设置管理 Cookie，返回 `{"csrf_token":"…"}` |
| `GET /api/auth/session` | 返回 `csrf_token`、`expires_at_unix_ms`、`bootstrap_pending` 和 `first_config_pending`，用于刷新页面后恢复 |
| `POST /api/auth/logout` | 撤销当前会话 |

登录请求为 `{"token":"…","remember":true}`，必须使用 `Content-Type: application/json`，并带与 `base_url` 一致的 `Origin`。

| `remember` | 会话期限 | Cookie |
| --- | --- | --- |
| `true` | 30 天 | 关闭浏览器后保留 |
| `false` 或省略 | 8 小时 | 关闭浏览器后失效 |

## 管理令牌

Core 首次启动时生成管理令牌，保存在 `<data_dir>/admin_token`，权限为 0600。终端只输出管理地址和文件路径，不输出令牌。登录和确认都不会删除这个文件。

### 首次领取

令牌在确认之前可以由**本机**的浏览器领取，WebUI 首次打开时用它显示令牌。

| 端点 | 作用 |
| --- | --- |
| `POST /api/auth/bootstrap` | 返回尚未确认的令牌，并建立会话。已经确认时返回 409 |
| `POST /api/auth/bootstrap/confirm` | 保留当前令牌并确认已保存 |
| `POST /api/auth/bootstrap/configure` | 提交 `{"token":"新令牌","confirmation":"再次输入的新令牌"}`，成功后使用新 Cookie 和响应中的 `csrf_token` |

新部署的 `first_config_pending` 为真时，本机领取或远程登录后均可保留或更换令牌。两种操作都要求同源浏览器会话和 CSRF，完成后整个部署不再提示。首次自定义令牌会撤销其他会话，当前会话保留原到期时间和持久化选择。已有部署升级时跳过首次配置。

领取只接受满足以下全部条件的请求，否则返回 403：

- 来自本机。设置了 `ALONABOT_CONTAINER=1` 时，也接受来自容器 IPv4 默认网关的请求，即宿主机经 Docker 网桥访问。
- Host 与 Origin 都是 `base_url` 的本机地址。
- 不带 `Forwarded`、`X-Forwarded-*` 和 `X-Real-IP`。

Docker 的 `userland-proxy` 可能让局域网请求也显示为来自网关，Core 无法区分。**因此确认之前，宿主端口只能绑定到 `127.0.0.1`**，否则能访问该端口的人都可能取得令牌和完整的管理权限。

### 初始化与更换

| 方式 | 用途 | Core 的状态 |
| --- | --- | --- |
| `alonabot admin token init` | 在首次启动前生成令牌 | 必须停止 |
| `alonabot admin token reset` | 令牌文件遗失时重新生成 | 必须停止 |
| `POST /api/auth/token/rotate` | 在线更换，使用 `token` 验证当前令牌 | 运行中 |

在线更换会更新令牌文件并撤销全部会话。只提交 `{"token":"当前令牌"}` 时，Core 随机生成令牌，在响应中返回并重新开放本机领取。自定义时另传 `new_token` 和 `confirmation`，两者去除首尾空白后须相同且非空。成功返回 204，自定义令牌不开放本机领取。

## 私有插件路由认证

插件的 HTTP 路由默认需要管理身份。路由可以用以下条件声明谁能访问：

| 条件 | 允许的请求 |
| --- | --- |
| `request.OwnPage`（缺省） | 会话有效，且来自该组件自己的页面 |
| `request.WebUI` | 任何已登录的管理会话，包括其他组件的页面 |
| `request.Check` | 由插件的回调决定 |

- 页面来源由 WebUI 写入的 `X-Alonabot-Page-Component` 判断，它必须唯一，并与目标组件 ID 一致。
- 使用管理 Cookie 时，`GET` 和 `HEAD` 以外的请求同样需要 `Origin` 和 `X-Alonabot-CSRF`。

### 失败响应

| 响应 | 原因 |
| --- | --- |
| 401，带 `X-Alonabot-Auth-Failure: 1` | Core 认证失败 |
| 403，不带该标记 | 登录有效，但请求来自其他组件的页面 |
| 401，不带该标记 | 插件自己返回的 401 |

### 判断顺序

1. Core 在唤醒组件前先判断全部条件。明确拒绝时直接返回，不唤醒组件。
2. 明确允许时，不执行 `request.Check` 的回调。只有结果取决于回调时，才由 SDK 执行。
3. 组件被唤醒后，Core 按实际的路由重新判断。

请求**依赖管理身份**通过时，才会得到 `AdminGrant` 凭证。例如 `OwnPage.Or(Check)` 通过页面身份进入时有凭证，只靠回调通过时没有。`WebUI.And(Check)` 要求两者都通过。
