# Core 设置

本页说明 `core_config.json` 的读取、校正、环境变量展开、写回与命令行覆盖，Core 唯一公开 HTTP 入口的 Host 校验、插件与 Adapter 路由转发和容器内监听，出站代理来源，以及渲染服务地址与凭据，面向部署 Core 的运维者、编写 HTTP 路由的组件作者与维护设置代码的贡献者。
更新时机：设置文件的读取、校正、写回规则、命令行覆盖、监听与 Host 规则、插件响应头、代理凭证、容器监听、`proxy`、`render` 或 `direct_secret_reveal` 设置变化时。

`run` 取得 core.lock 后读取 `<data_dir>/core_config.json`，Core 设置统一从这个 JSON 对象读取；文件不存在时以 0600 权限写入缺省内容。JSON 语法、重复键或根节点错误时，以 usage 退出码报告键路径与行列号。未知键保留并忽略，类型或取值错误在运行副本中校正，记录路径与原因。

键与缺省值见 [`internal/core/settings`](../../../../internal/core/settings)；`base_url` 缺省为 `http://127.0.0.1:7650`，管理入口与插件路由共用这个地址，见[HTTP 入口与路由](#http-入口与路由)。

`github_api_base`、`github_download_prefix` 和 `github_token` 位于 `core_config.json` 顶层。`github_token` 是可选秘密字符串，支持环境变量引用，缺省为空。它只用于官方 GitHub API 的公开仓库读取，显式填写 `https://api.github.com` 同样生效，其他主机不会收到令牌。管理端点和缓存规则见[组件下载镜像](../components/mirrors.md)。

`admins`、`command_prefixes`、`reply`、`default_locale`、`log.sources` 与 `adapters` 已支持解析与保存；`command_prefixes_by_instance` 按未知键保留原文并忽略，管理员 prune 时清理。

按账号区分前缀时，为该实例指定缺省配置文件，再经平台 API 保存前缀覆盖。本地 `run` 按监听、日志、代理与 Base URL 装配。

## 命令拒绝提示

要让用户知道命令为何被拒绝，在 `core_config.json` 中设置 `"reply": {"command_denied": true}`。默认关闭。开启后，用户带前缀输入静态路径命令时，Core 在原会话提示权限不足或命令、插件已停用。每条消息最多提示一次，连续触发没有频率限制，群聊中可能刷屏。

`GET/PUT /api/v1/profiles/{id}/platform` 使用同名字段 `reply.command_denied`。非默认 Profile 可用 `true` 或 `false` 单独设置，传 `null` 或省略该字段时跟随 `default`。保存 `default` 时，传 `null` 或省略该字段会保留当前值。

## 环境变量与文件写回

整个字符串值写成 `${NAME}` 时，读取时展开环境变量；NAME 由 `A-Z`、`a-z`、数字与下划线组成，首字符为字母或下划线。变量缺失时该值按不合法处理，恢复为缺省值并记校正记录。

`(*settings.File).Update` 在未展开的文档上编辑，校验后以 0600 临时文件替换原文件，保留其他键的顺序与 `${...}` 写法，新键追加到所在对象末尾；写回使用两个空格缩进并以换行结束。文件没有格式版本：不是合法 JSON 对象时拒绝启动，其中不合法的值按配置 schema 校正，不改写文件。

## Core 设置的校正

Core 设置的记录由 `GET /api/v1/core/settings/corrections` 读取，清理由 `POST /api/v1/core/settings/prune` 写回。插件配置与 Adapter 实例配置的校正分别见[组件配置更新](../components/config-updates.md#配置校正与清理)与[Adapter 实例](../conversations/adapter-instances.md#实例配置)。

## 设置生效与命令行覆盖

部署运行中，手改设置后重启 Core 生效；[开发运行](../../../agent/development/local-run.md#开发运行与热部署)按变化刷新设置与开发实例，监听地址等启动时装配的设置仍需重启 Core。`--listen`、`--log-level`、`--log-format` 只在命令行显式给出时覆盖设置，只对本次运行有效，文件内容保持不变。`base_url` 为本机 http 地址且端口与 `listen` 相同时，端口随 `--listen` 改变；指向反向代理的地址保持不变：
```fish
alonabot run --data-dir ./data --listen 127.0.0.1:8080
```

## 相关设置

- 管理令牌：[管理认证](authentication.md)
- Go 下载与模块代理：[源码构建](../components/source-build.md#go-下载与模块代理)
- GitHub 镜像：[组件下载镜像](../components/mirrors.md)
- 调优参数：[调优参数](tuning.md)
- 日志级别与正文开关：[日志摘要与详情](../observability/logs.md)
- 休眠：[插件休眠](../conversations/hibernation.md)

## HTTP 入口与路由

### 监听与 Host

Core 在 `listen` 地址（缺省 `127.0.0.1:7650`）上提供唯一的公开 HTTP 入口。请求 Host 的主机名须匹配 `base_url`：`/plugins/{id}/...` 转发给该插件当前 Session 的路由，其余路径交给管理处理器；其他 Host 返回 421。

缺省设置下，lifecycle 示例的私有页面地址为 `http://127.0.0.1:7650/plugins/demo/page`。listen 为非 loopback 地址时，`base_url` 必须是 https，或者配置非空的 `trusted_proxies`（由可信反代终止 TLS），设置文件与 `--listen` 都按此校验。

### 插件响应头

插件路由的全部响应（含 Core 的错误响应）统一设置 `Content-Security-Policy: sandbox allow-scripts allow-forms allow-popups` 与 `X-Content-Type-Options: nosniff`，覆盖插件的同名头。

Core 清除插件设置的全部 `Set-Cookie` 和 `Access-Control-Allow-*`（含 trailer），Cookie 只以 WARN 记录名称；缺失 Content-Type 时补 `application/octet-stream`。只有页面静态资源带 `Access-Control-Allow-Origin: *`。

私有插件路由的认证见[管理认证](authentication.md#私有插件路由认证)。

### Adapter 路由与代理凭证

Adapter 按[接收平台的回调](https://alonabot.github.io/docs/develop/adapter-http#接收平台的回调)声明路由。Core 在统一端口的 `/plugins/<Adapter 包 ID>/...` 下提供这些路由，例如 OneBot 11 反向 WebSocket。与插件共用[请求权限规则](authentication.md#私有插件路由认证)。

公开入口显式声明 `.Permission(request.Anyone)`。平台回调用 `.Permission(request.Check(verify))`，回调可读取平台 `Authorization`、方法、路径、原始查询串和远端地址，无法读取正文。Core 清除外部 `X-Alonabot-*`、Cookie、代理凭证与管理令牌，包括重复头和 trailer。`Decision` 零值拒绝并返回 403。独立监听的 `Bot.Handler` 将 `OwnPage` 和 `WebUI` 视为假。

两者都会清除入站的 Cookie、CSRF、Forwarded 与 X-Forwarded-*，并注入内部代理凭证；SDK 先恒定时间比较该凭证，比较后移除，再进入用户 Handler。

WebSocket Upgrade 由代理双向转发，连接寿命不受普通请求期限限制，路由撤销或 Session 失效时由 Core 关闭。

### 容器内的监听

端口只发布到宿主的 `127.0.0.1`。镜像设置 `ALONABOT_CONTAINER=1` 时，缺省监听为 `0.0.0.0:7650`，`base_url` 仍为 `http://127.0.0.1:7650`；显式 `listen` 优先。该容器例外实际生效时，启动日志输出一次 WARN 提醒宿主本机发布规则。

首次领取令牌前的端口绑定要求见[管理认证](authentication.md#首次领取)。

### 远程管理

远程管理可使用 `ssh -N -L 7650:127.0.0.1:7650 user@host`，再打开本机地址；HTTPS 反代部署按[监听与 Host](#监听与-host) 配置 `base_url` 和 `trusted_proxies`。

## 出站代理

### 代理来源

CLI 和 `embedded.New().Run()` 启动时将 `proxy` 应用于进程的 `HTTP_PROXY` 与 `HTTPS_PROXY`，为空时沿用已有环境。

宿主调用 `embedded.New().Start(ctx)` 时，Core 出站请求使用本次 Core 的 `proxy`，保留宿主的 `NO_PROXY`，未设置 `proxy` 时沿用宿主环境。已安装组件通过子进程环境取得代理。同进程组件使用宿主进程的代理设置，因此嵌入模式下 Telegram 的 `proxy_mode=core` 使用宿主代理。

适配器也可以通过自己的账号配置单独指定代理。

### 读写与生效

`GET`/`PUT /api/v1/core/downloads` 同时读写 `proxy`，见[源码构建](../components/source-build.md#go-下载与模块代理)。修改 `proxy` 后要重启 Core。由插件进程直接发起的图片渲染见[渲染服务设置](#渲染服务设置)。

## 查看已保存的秘密

配置读取接口只用 `{"$secret_set":true}` 报告秘密已设置。原值逐个读取，响应为 `{"value":"…"}`：

| 位置 | 方法与路径 |
| --- | --- |
| 组件配置，包括官方 Agent 的模型提供商 | `POST /api/v1/secrets/{plugin}/{path}/reveal` |
| Adapter 实例配置 | `POST /api/v1/instances/{id}/secrets/{path}/reveal` |
| GitHub 令牌（保留环境变量引用原文） | `POST /api/v1/core/github/token/reveal` |
| 渲染服务令牌 | `POST /api/v1/core/render/token/reveal` |

`path` 用点连接各段，数组下标单独占一段，键内的 `~` 与 `.` 分别写成 `~0` 与 `~1`。实例配置和渲染令牌返回设置文件中的原文，`${NAME}` 引用不展开。由宿主代码提供的配置不能读取。

`core_config.json` 的 `direct_secret_reveal` 缺省为 `false`，此时请求体须再次提交管理令牌 `{"token":"…"}`，否则返回 403。设为 `true` 后可省略请求体，任何通过管理认证的会话都能读取全部秘密。`GET`/`PUT /api/v1/core/secret-reveal` 读写 `{"direct":true}`，开启时须附带 `token`，关闭时不需要，修改立即生效。每次成功读取都写入一条 Core 日志，只含位置，不含原值。

## 渲染服务设置

### 部署与设置

按 [htmlrender 部署指南](https://github.com/AlonaBot/htmlrender/blob/v0.2.0/docs/deployment.zh-CN.md) 启动服务。在 Core 的 `core_config.json` 填入 Core 和组件进程均可访问的地址：

```json
{"render":{"enabled":true,"endpoint":"http://127.0.0.1:8999","token":"${RENDER_TOKEN}"}}
```

新安装时 `enabled` 为 `false`，地址与令牌为空。旧文件省略 `enabled` 时，按展开、校正后的地址非空启用。只修改开关会保留地址和令牌。开启后空地址表示尚未配置，空 token 适用于无需鉴权的服务。地址须为带主机的 HTTP(S) 基址，省略用户名、密码、查询和片段。手工文件中的无效地址在运行时校正为空，管理接口写入无效地址时返回 400。token 支持完整的环境变量引用。使用管理接口更新设置，或编辑文件后重读 Core 设置，下一次渲染立即使用新值。

### 管理端点

以下端点沿用管理认证。先保存设置，再查询状态或执行试渲染。

| 方法与路径 | 请求 | 成功响应 |
| --- | --- | --- |
| `GET /api/v1/core/render` | 无请求体 | `{"enabled":true,"endpoint":"http://renderer:8999","token":{"$secret_set":true}}` |
| `PUT /api/v1/core/render` | `{"enabled":true,"endpoint":"http://renderer:8999","token":"${RENDER_TOKEN}"}` | `{}` |
| `GET /api/v1/core/render/status` | 无请求体 | `{"status":"ready","enabled":true,"endpoint":"http://renderer:8999","configured":true,"service":{"version":"0.2.0","capabilities":["restricted"],"engines":{"chromium":{"state":"ready","concurrency":1}}}}` |
| `POST /api/v1/core/render/test` | `{}` 或空请求体 | `{"ok":true,"image":{"media_type":"image/png","data_base64":"…","width":408,"height":178},"duration_ms":52,"engine":"chromium"}` |

PUT 省略字段或传 `enabled: null`、`endpoint: null` 保留原值。`token` 接受字符串或完整环境变量引用，显式 `null` 或空串清除。非法地址和提交占位对象返回 400。旧文件缺少 `enabled` 时，首次 PUT 会保存修改前的有效开关，显式传入布尔值时以请求为准。关闭只需 `{"enabled":false}`。

`configured` 仅表示地址非空。`disabled`（关闭）和 `unconfigured`（已开启、地址空）跳过网络访问。其余情况仅查公开的 `/healthz`，成功时附 `service`，引擎可带 `error`，旧服务的 `capabilities` 可为 `null`。含 `restricted` 时为 `ready`，否则为 `restricted_unsupported`。查询失败返回 `status: "unavailable"`，附 `error_stage` 和脱敏的 `error`。健康检查不验证令牌。健康检查和试渲染的 HTTP 错误优先提取 JSON 的 `error` 文本，回传前遮盖令牌原文及其 JSON 转义形式。

试渲染先检查开关、地址和能力，再用已保存的凭据提交固定的受限 Chromium 文档。`data_base64` 为原始 PNG 的 Base64，Core 完整解码 PNG 并核对 `X-Render-Width`、`X-Render-Height`（像素），图片损坏或尺寸头缺失、无效、与图片不符时返回 `response` 阶段错误。`duration_ms` 为后端耗时。最近一次结果由界面单独保存。服务失败仍返回 HTTP 200，例如 `{"ok":false,"error_stage":"auth","error":"render service returned HTTP 401: invalid bearer token"}`。失败时省略耗时。阶段包括 `config`（设置）、`connect`（连接）、`health`（健康检查 HTTP 错误）、`capability`（缺受限能力）、`request`（构造请求）、`auth`（鉴权）、`input`（输入）、`render`（渲染）和 `response`（读取或解析响应）。

### 插件访问

插件直接向受信任的服务发出 HTTP 请求。跨容器部署时填写插件容器可访问的服务名。HTTP 客户端沿用进程的 `HTTP_PROXY`、`HTTPS_PROXY` 和 `NO_PROXY`，局域网渲染地址需直连时加入 `NO_PROXY`。Core 只向已就绪的组件提供设置。图片、素材和文档内容由插件与渲染服务直接交换。

组件读取设置的协议见[渲染设置](../../protocol/builtin-services.md#渲染设置)。
