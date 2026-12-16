# Core 设置

本页说明 `core_config.json` 的读取、校正、环境变量展开、写回与命令行覆盖，Core 唯一公开 HTTP 入口的 Host 校验、插件与 Adapter 路由转发和容器内监听，出站代理来源，以及渲染服务地址与凭据，面向部署 Core 的运维者、编写 HTTP 路由的组件作者与维护设置代码的贡献者。
更新时机：设置文件的读取、校正、写回规则、命令行覆盖、监听与 Host 规则、插件响应头、代理凭证、容器监听、`proxy` 或 `render` 设置变化时。

`run` 取得 core.lock 后读取 `<data_dir>/core_config.json`，Core 设置统一从这个 JSON 对象读取；文件不存在时以 0600 权限写入缺省内容。JSON 语法、重复键或根节点错误时，以 usage 退出码报告键路径与行列号。未知键保留并忽略，类型或取值错误在运行副本中校正，记录路径与原因。

键与缺省值见 [`internal/core/settings`](../../../../internal/core/settings)；`base_url` 缺省为 `http://127.0.0.1:7650`，管理入口与插件路由共用这个地址，见[HTTP 入口与路由](#http-入口与路由)。

`admins`、`command_prefixes`、`reply`、`default_locale`、`log.sources` 与 `adapters` 已支持解析与保存；`command_prefixes_by_instance` 按未知键保留原文并忽略，管理员 prune 时清理。

按账号区分前缀时，为该实例指定缺省配置文件，再经平台 API 保存前缀覆盖。本地 `run` 按监听、日志、代理与 Base URL 装配。

## 环境变量与文件写回

整个字符串值写成 `${NAME}` 时，读取时展开环境变量；NAME 由 `A-Z`、`a-z`、数字与下划线组成，首字符为字母或下划线。变量缺失时该值按不合法处理，恢复为缺省值并记校正记录。

`(*settings.File).Update` 在未展开的文档上编辑，校验后以 0600 临时文件替换原文件，保留其他键的顺序与 `${...}` 写法，新键追加到所在对象末尾；写回使用两个空格缩进并以换行结束。文件没有格式版本：不是合法 JSON 对象时拒绝启动，其中不合法的值按配置 schema 校正，不改写文件。

## Core 设置的校正

Core 设置的记录由 `GET /api/v2/core/settings/corrections` 读取，清理由 `POST /api/v2/core/settings/prune` 写回。插件配置与 Adapter 实例配置的校正分别见[组件配置更新](../components/config-updates.md#配置校正与清理)与[Adapter 实例](../conversations/adapter-instances.md#实例配置)。

## 设置生效与命令行覆盖

部署运行中，手改设置后重启 Core 生效；[开发运行](../../../agent/development/local-run.md#开发运行与热部署)按变化刷新设置与开发实例，监听地址等启动时装配的设置仍需重启 Core。`--listen`、`--log-level`、`--log-format` 只在命令行显式给出时覆盖设置，只对本次运行有效，文件内容保持不变：
```fish
alonabot run --data-dir ./data --listen 127.0.0.1:8080
```

## 相关设置

- 管理令牌：[管理认证](authentication.md)
- Go 下载与模块代理：[源码构建](../components/source-build.md#go-下载与模块代理)
- GitHub 镜像：[组件下载镜像](../components/mirrors.md)
- 调优参数：[调优参数](tuning.md)
- 日志级别与正文开关：[日志摘要与详情](../observability/logs.md)
- 消息归档：[消息归档策略](../conversations/profiles.md#消息归档策略)
- 休眠：[插件休眠](../conversations/hibernation.md)

## HTTP 入口与路由

### 监听与 Host

Core 在 `listen` 地址（缺省 `127.0.0.1:7650`）上提供唯一的公开 HTTP 入口。请求 Host 的主机名须匹配 `base_url`：`/plugins/{id}/...` 转发给该插件当前 Session 的路由，其余路径交给管理处理器；其他 Host 返回 421。

缺省设置下，lifecycle 示例的私有页面地址为 `http://127.0.0.1:7650/plugins/demo/page`。listen 为非 loopback 地址时，`base_url` 必须是 https，或者配置非空的 `trusted_proxies`（由可信反代终止 TLS），设置文件与 `--listen` 都按此校验。

### 插件响应头

插件路由的全部响应（含 Core 的错误响应）统一设置 `Content-Security-Policy: sandbox allow-scripts allow-forms allow-popups` 与 `X-Content-Type-Options: nosniff`，覆盖插件的同名头。

Core 清除插件设置的全部 `Set-Cookie` 和 `Access-Control-Allow-Credentials`（含 trailer），Cookie 只以 WARN 记录名称；缺失 Content-Type 时补 `application/octet-stream`。HTML 页面按此沙箱策略返回。

私有插件路由的认证见[管理认证](authentication.md#私有插件路由认证)。

### Adapter 路由与代理凭证

Adapter 按[接收平台的回调](https://alonabot.github.io/docs/develop/adapter#接收平台的回调)声明路由。Core 在统一端口的 `/plugins/<Adapter 包 ID>/...` 下提供这些路由，例如 OneBot 11 反向 WebSocket。路由规则与插件相同：私有路由需要 Core 会话，非 GET/HEAD 的 Cookie 请求还要验证 CSRF 与 Origin。

`Auth` 的零值要求 Core 会话；使用 `.Auth(web.AuthPlatformToken)` 时，Core 代理保留入站的 `Authorization`，由 Adapter 校验平台凭证并按平台约定响应。插件路由的 `Authorization` 一律被清除。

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

`GET`/`PUT /api/v2/core/downloads` 同时读写 `proxy`，见[源码构建](../components/source-build.md#go-下载与模块代理)。修改 `proxy` 后要重启 Core。由插件进程直接发起的图片渲染见[渲染服务设置](#渲染服务设置)。

## 渲染服务设置

### 部署与设置

按 [htmlrender 部署指南](https://github.com/AlonaBot/htmlrender/blob/v0.1.0/docs/deployment.zh-CN.md) 启动服务。在 Core 的 `core_config.json` 填入插件进程可访问的地址：

```json
{"render":{"endpoint":"http://127.0.0.1:8999","token":"${RENDER_TOKEN}"}}
```

两个字段缺省均为空。空地址停用渲染，空 token 适用于无需鉴权的服务。地址须为带主机的 HTTP(S) 基址，省略用户名、密码、查询和片段。手工文件中的无效地址在运行时校正为空，管理接口写入无效地址时返回 400。token 支持完整的环境变量引用。使用管理接口更新设置，或编辑文件后重读 Core 设置，下一次渲染立即使用新值。

### 管理端点

`GET`/`PUT /api/v2/core/render`。GET 返回 `{"endpoint":"http://renderer:8999","token":{"$secret_set":true}}`。PUT 返回 `{}`。

省略字段即保留，`endpoint: null` 也保留地址。token 接受字符串或完整环境变量引用，显式 `null` 或空串清除。非法地址和提交占位对象返回 400。保存后下一次渲染生效。

### 插件访问

插件直接向受信任的服务发出 HTTP 请求。跨容器部署时填写插件容器可访问的服务名。HTTP 客户端沿用进程的 `HTTP_PROXY`、`HTTPS_PROXY` 和 `NO_PROXY`，局域网渲染地址需直连时加入 `NO_PROXY`。Core 只向已就绪的组件提供设置。图片、素材和文档内容由插件与渲染服务直接交换。

组件读取设置的协议见[渲染设置](../../protocol/builtin-services.md#渲染设置)。
