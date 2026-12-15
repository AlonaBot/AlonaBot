# Core 设置与 HTTP 入口

`run` 取得 core.lock 后读取 `<data_dir>/core_config.json`，Core 设置统一从这个 JSON 对象读取；文件不存在时以 0600 权限写入缺省内容。JSON 语法、重复键或根节点错误时，以 usage 退出码报告键路径与行列号。未知键保留并忽略，类型或取值错误在运行副本中校正，记录路径与原因。

键与缺省值见 [`internal/core/settings`](../../../../internal/core/settings)；`base_url` 缺省为 `http://127.0.0.1:7650`，管理入口与插件路由共用这个地址。

`admins`、`command_prefixes`、`reply`、`default_locale`、`log.sources` 与 `adapters` 已支持解析与保存；`command_prefixes_by_instance` 按未知键保留原文并忽略，管理员 prune 时清理。

按账号区分前缀时，为该实例指定缺省配置文件，再经平台 API 保存前缀覆盖。本地 `run` 按监听、日志、代理与 Base URL 装配。

## 环境变量与文件写回

整个字符串值写成 `${NAME}` 时，读取时展开环境变量；NAME 由 `A-Z`、`a-z`、数字与下划线组成，首字符为字母或下划线。变量缺失时该值按不合法处理，恢复为缺省值并记校正记录。

`(*settings.File).Update` 在未展开的文档上编辑，校验后以 0600 临时文件替换原文件，保留其他键的顺序与 `${...}` 写法，新键追加到所在对象末尾；写回使用两个空格缩进并以换行结束。文件没有格式版本：不是合法 JSON 对象时拒绝启动，其中不合法的值按配置 schema 校正，不改写文件。

## 配置校正与清理

### 插件配置

插件由 SDK 先执行 `OnConfigLoad(ctx, raw)`，再补值与校正；`GET /api/v2/plugins/{id}/config` 返回 Active 的 `corrections` 和 `unknown`。

`POST /api/v2/plugins/{id}/config/prune` 从 Active 删除无效键并保存为 Pending，随后调用配置 apply 生效，或显式 reload 创建新代次。

开发组件也按此顺序清理：reload 时原子更新其编辑文件，成功启动后清除 Pending；之后的 restart 保持清理结果。

### Core 设置

Core 设置的记录由 `GET /api/v2/core/settings/corrections` 读取，清理由 `POST /api/v2/core/settings/prune` 写回。

### 实例配置

Adapter 实例的 GET 响应也带 `corrections` 与 `unknown`，`POST /api/v2/adapters/{adapter_id}/instances/{instance_id}/prune` 只删除该实例的无效键，保留其他值与 `${...}` 原文；实例校正与 required 检查独立进行，失败实例保留可修订的配置，其余实例继续启动。

端点与生效方式见 [管理 API](api.md#管理-api)。

### 配置准备与迁移期限

配置准备沿用 `internal/tune` 的 `PHASE_CONFIG`（缺省 60s），覆盖 OnConfigLoad、补值与校正及 required 校验；`PHASE_MIGRATION`（缺省 15m）用于数据库迁移，参数表见 `alonabot tune list`。

## 设置生效与命令行覆盖

部署运行中，手改设置后重启 Core 生效；[开发运行](../../development/local-run.md#开发运行与热部署)按变化刷新设置与开发实例，监听地址等启动时装配的设置仍需重启 Core。`--listen`、`--log-level`、`--log-format` 只在命令行显式给出时覆盖设置，只对本次运行有效，文件内容保持不变：
```fish
alonabot run --data-dir ./data --listen 127.0.0.1:8080
```

### 日志级别

用 `alonabot logs --level critical` 只看严重故障，或用 `alonabot run --log-level critical` 为本次启动提高全局输出阈值。

运行中用 `alonabot log-level global critical` 保存全局阈值，用 `alonabot log-level <组件 ID> critical` 单独设置来源。查询筛选与输出设置见 [管理 API](api.md#管理-api)。

## HTTP 入口与路由

Core 在 `listen` 地址（缺省 `127.0.0.1:7650`）上提供唯一的公开 HTTP 入口。请求 Host 的主机名须匹配 `base_url`：`/plugins/{id}/...` 转发给该插件当前 Session 的路由，其余路径交给管理处理器；其他 Host 返回 421。

缺省设置下，lifecycle 示例的私有页面地址为 `http://127.0.0.1:7650/plugins/demo/page`。listen 为非 loopback 地址时，`base_url` 必须是 https，或者配置非空的 `trusted_proxies`（由可信反代终止 TLS），设置文件与 `--listen` 都按此校验。

### 插件响应头

插件路由的全部响应（含 Core 的错误响应）统一设置 `Content-Security-Policy: sandbox allow-scripts allow-forms allow-popups` 与 `X-Content-Type-Options: nosniff`，覆盖插件的同名头。

Core 清除插件设置的全部 `Set-Cookie` 和 `Access-Control-Allow-Credentials`（含 trailer），Cookie 只以 WARN 记录名称；缺失 Content-Type 时补 `application/octet-stream`。HTML 页面按此沙箱策略返回。

### Adapter 路由与代理凭证

Adapter 实现 `adapter.HTTPRegistrar`，在 `RegisterHTTP(routes web.Registrar)` 中用 `routes.HTTP(method, path).Handle(handler)` 声明路由。

Core 在统一端口的 `/plugins/<Adapter 包 ID>/...` 下提供这些路由，例如 OneBot 11 反向 WebSocket。路由规则与插件相同：私有路由需要 Core 会话，非 GET/HEAD 的 Cookie 请求还要验证 CSRF 与 Origin。

`Auth` 的零值要求 Core 会话；使用 `.Auth(web.AuthPlatformToken)` 时，Core 代理保留入站的 `Authorization`，由 Adapter 校验平台凭证并按平台约定响应。插件路由的 `Authorization` 一律被清除。

两者都会清除入站的 Cookie、CSRF、Forwarded 与 X-Forwarded-*，并注入内部代理凭证；SDK 先恒定时间比较该凭证，比较后移除，再进入用户 Handler。

WebSocket Upgrade 由代理双向转发，连接寿命不受普通请求期限限制，路由撤销或 Session 失效时由 Core 关闭。

## 出站代理

CLI 和 `embedded.New().Run()` 启动时将 `proxy` 应用于进程的 `HTTP_PROXY` 与 `HTTPS_PROXY`，为空时沿用已有环境。

宿主调用 `embedded.New().Start(ctx)` 时，Core 出站请求使用本次 Core 的 `proxy`，保留宿主的 `NO_PROXY`，未设置 `proxy` 时沿用宿主环境。已安装组件通过子进程环境取得代理。同进程组件使用宿主进程的代理设置，因此嵌入模式下 Telegram 的 `proxy_mode=core` 使用宿主代理。

适配器也可以通过自己的账号配置单独指定代理。

## Go 下载与模块代理

`go_download_base`（缺省 `https://go.dev/dl/`，可填 `https://golang.google.cn/dl/`）与 `goproxy`（缺省 `https://proxy.golang.org,direct`）只用于[源码构建](installation.md#源码构建)。

`go_download_base` 须使用以 `/` 结尾的 HTTPS 地址；两项修改均从下一次下载生效，无需重启。`GET`/`PUT /api/v2/core/downloads` 读写这两项以及网络代理 `proxy`；修改 `proxy` 后要重启 Core。GitHub API 与归档地址见[组件下载镜像](mirrors.md#组件下载镜像)。

由插件进程直接发起的图片渲染见[渲染服务](#渲染服务)。

## 管理令牌

首次启动统一以 0600 权限持久保存 `<data_dir>/admin_token`，仅输出管理地址和文件路径。本机 WebUI 自动展示待确认的 token；复制保存后点击“我已保存”。远程浏览器可显式读取：
```fish
alonabot admin-token show --data-dir ./data
```

`show` 直接读取持久凭据，可在 Core 运行时执行。普通登录使用 `POST /api/auth/login`，要求受控 Origin 和 JSON token，成功返回管理 Cookie 与 CSRF。登录和确认保留文件。

### 私有插件路由认证

私有插件路由复用管理认证：有效管理 Cookie 或 Bearer token；Cookie 认证的非 GET/HEAD 请求还须携带 `X-Alonabot-CSRF` 与受控 Origin，校验失败返回 401。公开路由无需管理会话，由插件按其声明的回调来源校验规则处理。转发给插件前，Core 清除管理 Cookie、Authorization 与 CSRF 头。

### 令牌初始化与轮换

启动前可运行 `alonabot admin-token init --data-dir ./data`。凭据文件遗失时显式执行 `admin-token reset`，旧凭据与会话随之失效，新代次重新待确认；init/reset 输出文件位置，无需 TTY，均须先停止 Core。

Core 运行且持有当前 token 时，可通过 `POST /api/auth/token/rotate` 在线轮换。响应和持久文件同步更新；旧会话全部撤销，新代次重新待确认。CLI 自动读取更新后的文件。

## 调优参数

调优参数在启动时解析；修改后重启生效。

`default` 的前缀与 `reply` 属于 `core_config.json`；配置文件覆盖集合沿用固定 4 MiB 帧上限，`core.profile.*` 与 `sdk.profile.set_overrides` 沿用普通 RPC 的期限与 Session 预算（`internal/tune/params.go`）。查看全部调优参数及当前生效值：
```fish
alonabot tune list
alonabot --args REQUEST_TIMEOUT=2s tune list
alonabot run --data-dir ./data --args REQUEST_TIMEOUT=2s --args ./tuning.txt
```

`--args` 可重复，放在子命令前后均生效，后出现的覆盖先出现的。直接参数支持逗号分隔的 `KEY=VALUE`；文件每行一项，空行和以 `#` 开头的注释行会被忽略。时长使用 `2s` 等 Go 时长格式；大小使用 `B`、`KiB`、`MiB`、`GiB`，`MB` 等十进制单位会报错。`run` 将最终覆盖值及出处记为 WARN。

`OPTIONS_PAGE` 的默认值和范围见 [`internal/tune/params.go`](../../../../internal/tune/params.go)，可用 `alonabot tune list` 查看；聊天目录每页的上限取当前 Core 生效值的十倍，请求的 `limit` 仍缺省为 50。

## 消息归档

管理端经 `GET /api/v2/profiles/{id}/history` 读取、`PUT` 整体替换当前 Profile 的策略，含 `default`。例如 `{"enabled":true,"days":30,"per_session":10000}`。

各 Profile 独立，缺省关闭，`days` 省略或为零时保留 30 天，`per_session` 省略或为零时不限条数。两项同时配置时先达到任一上限即清理。开启前须提示所有已安装插件均可读取已启用的归档。

## 容器内的监听与首次领取

端口只发布到宿主的 `127.0.0.1`。镜像设置 `ALONABOT_CONTAINER=1` 时，缺省监听为 `0.0.0.0:7650`，`base_url` 仍为 `http://127.0.0.1:7650`；显式 `listen` 优先。该容器例外实际生效时，启动日志输出一次 WARN 提醒宿主本机发布规则。

远程管理可使用 `ssh -N -L 7650:127.0.0.1:7650 user@host`，再打开本机地址；HTTPS 反代部署按 [Core 设置与 HTTP 入口](#core-设置与-http-入口) 配置 `base_url` 和 `trusted_proxies`。

先保持宿主端口绑定 `127.0.0.1`，在本机完成首次令牌确认后，再改为绑定 `0.0.0.0` 或其他非回环地址。Docker 的 `userland-proxy` 可能让局域网请求也显示为网关来源；确认前，能访问该端口的人可能领取令牌并取得完整管理权限。

首次领取接口 `POST /api/auth/bootstrap` 接受本机直连。`ALONABOT_CONTAINER=1` 时，也接受经 Docker 网桥访问、来源为 `/proc/net/route` 中 IPv4 默认网关的请求。

Host 与 Origin 仍须匹配 `base_url` 的本机地址；带 `Forwarded`、`X-Forwarded-*` 或 `X-Real-IP` 的请求会被拒绝。确认后接口停止返回令牌。

## 渲染服务

按 [htmlrender 部署指南](https://github.com/AlonaBot/htmlrender/blob/v0.1.0/docs/deployment.zh-CN.md) 启动服务。在 Core 的 `core_config.json` 填入插件进程可访问的地址：

```json
{"render":{"endpoint":"http://127.0.0.1:8999","token":"${RENDER_TOKEN}"}}
```

两个字段缺省均为空。空地址停用渲染，空 token 适用于无需鉴权的服务。地址须为带主机的 HTTP(S) 基址，省略用户名、密码、查询和片段。手工文件中的无效地址在运行时校正为空，管理接口写入无效地址时返回 400。token 支持完整的环境变量引用。使用 [管理接口](api.md#管理-api) 更新设置，或编辑文件后重读 Core 设置，下一次渲染立即使用新值。

插件直接向受信任的服务发出 HTTP 请求。跨容器部署时填写插件容器可访问的服务名。HTTP 客户端沿用进程的 `HTTP_PROXY`、`HTTPS_PROXY` 和 `NO_PROXY`，局域网渲染地址需直连时加入 `NO_PROXY`。Core 只向已就绪的组件提供设置。图片、素材和文档内容由插件与渲染服务直接交换。

插件用法见 [渲染图片](../../development/rendering.md)。
