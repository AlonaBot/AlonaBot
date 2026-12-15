# 管理 API

使用[Core 设置与 HTTP 入口](settings.md)中的受控 `base_url` 与认证方式。Core API 主版本 2 位于 `/api/v2/`，认证位于 `/api/auth/`。JSON 写请求使用 `Content-Type: application/json`。

## 请求认证

CLI 发送 `Authorization: Bearer <管理 token>`；浏览器使用管理 Cookie，GET/HEAD 之外再带受控 `Origin` 与 `X-Alonabot-CSRF`。

### 登录与会话

`POST /api/auth/login` 接收 `{"token":"…","remember":true}`，返回 `{"csrf_token":"…"}` 并设置 Cookie：`remember` 为真时会话 30 天且 Cookie 持久，省略或为假时会话 8 小时、Cookie 随浏览器关闭失效。

刷新后用 `GET /api/auth/session` 恢复 CSRF，`POST /api/auth/logout` 撤销会话。登录和确认保留持久 token 文件。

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

## 管理端点

### Core 身份与组件

- `GET /api/v2/core`（含 `version`、`listen`、`admin_api_major`、`started_at`）
- `GET /api/v2/packages`

### Core 管理员

- `GET /api/v2/admins` 读取管理员名单。
- 按身份调用 `add` 或 `remove` 修改名单：`POST /api/v2/admins/add` 和 `POST /api/v2/admins/remove` 接收 `{"user":"<adapter_id>:<external_user_id>"}`

### 资源与运行遥测

`GET /api/v2/core/telemetry?window=5m|15m|30m`，默认 `30m`；返回宿主机摘要、全局与 Core 进程 CPU%（宿主机归一化 0–100%）/RSS/Uptime、按角色汇总、逐组件进程树指标与内存环形历史，非法窗口返回 400。

遥测响应及历史点的可选 `error` 字段保留采样错误。部分采样失败时仍返回已取得的读数；带 `error` 的总计与曲线点包含未完整采集的指标，缺项以零值占位。目标列表读取失败时保留上一份快照并附错误；取消采样不发布新快照。

### Core 生命周期与自更新

- `GET /api/v2/core/lifecycle` 查询运行形态与能力守卫（仅 CLI 等支持重启接管的启动入口报告 `can_restart: true`）
- `POST /api/v2/core/lifecycle/restart`（空体或 `{}`，返回 202）与 `POST /api/v2/core/lifecycle/shutdown`（`{"confirm":true}`，返回 202）执行优雅重启与停机
- `GET /api/v2/core/update/status` 与 `POST /api/v2/core/update/apply`（可选 `target_version`）执行校验与原子替换自更新（Windows 返回 `can_self_update: false`，apply 返回 412，重启与停机保持可用）
- 与组件管理任务的双向并发冲突返回不含 `affected` 的 409。

### 安装

`POST /api/v2/packages/install`，使用导出 `InstallRequest` 字段 `Archive`、`Source`、`ID`、`Confirm`、`Replace`、`Build`、`Ref`，见[管理类型](../../../../internal/core/manage/install.go)。

`Build` 返回 202 与任务 ID，见[源码构建](installation.md#源码构建)

### 后台任务

- `GET /api/v2/tasks`
- `GET`/`DELETE /api/v2/tasks/{id}`

### 构建环境

`GET`/`DELETE /api/v2/core/build-environment`，DELETE 可带 `?part=toolchain|cache`

### Go 下载与网络代理

`GET`/`PUT /api/v2/core/downloads`，`{"go_download_base":"https://go.dev/dl/","goproxy":"https://proxy.golang.org,direct","proxy":""}`；PUT 只更新给出的字段，非法值返回 400。

### 渲染服务

`GET`/`PUT /api/v2/core/render`。GET 返回 `{"endpoint":"http://renderer:8999","token":{"$secret_set":true}}`。PUT 返回 `{}`。

省略字段即保留，`endpoint: null` 也保留地址。token 接受字符串或完整环境变量引用，显式 `null` 或空串清除。非法地址和提交占位对象返回 400。保存后下一次渲染生效。

### 启用、停用、重启、重载

`POST /api/v2/packages/{action}`，`{"id":"demo"}`；disable 可能要求 `confirm`

### 更新

`POST /api/v2/packages/update`，`{"id":"demo","confirm":false,"install":{"Source":"owner/repo"}}`

### 回退

`POST /api/v2/packages/rollback`，`{"id":"demo","generation":"retained-generation","confirm":false}`

### 固定版本

`POST /api/v2/packages/pin`，`{"id":"demo","constraint":"1.2.3"}`，空串解除。

### 卸载

`POST /api/v2/packages/uninstall`，`{"id":"demo","purge":0,"confirm":false}`，清理前展示实际对象。

### Active 配置

`GET /api/v2/plugins/{id}/config`，查看 `active_revision`、`corrections` 与 `unknown`

### 编辑 Pending

`PUT`/`PATCH /api/v2/plugins/{id}/config/pending`，带 `base_generation`、新客户端的 `base_revision` 和完整 `config` 或 RFC 7396 `patch`；`DELETE` 丢弃 Pending。

### 导入与应用

`POST /api/v2/plugins/{id}/config/import` 将编辑文件导入 Pending。

`POST /api/v2/plugins/{id}/reload` 准备并提交。

### 配置应用

`POST /api/v2/plugins/{id}/config/apply`，带唯一 `operation_id`、`base_generation`、`base_revision`；返回 `state`、`mode`、`revision`、`changed_paths` 与可选 `error_message`

### 配置操作查询

`GET /api/v2/plugins/{id}/config/operations/{operation_id}`，核对原操作的实际结果。

### Adapter 实例

- `GET /api/v2/adapter/instances`
- `POST /api/v2/adapter/instances/{create,start,stop,delete}`
- create 用 `package_id`、`instance_id`、`config`、可选 `confirm`，其余用 `instance_id`
- 列表的 `package_state` 为所属 Adapter 组件的 `enabled`、`disabled` 或 `not_installed`（未安装或已卸载，实例配置保留）。

### 实例配置

- `GET /api/v2/adapters/{adapter_id}/instance-schema`
- `GET`/`PUT`/`DELETE /api/v2/adapters/{adapter_id}/instances/{instance_id}`
- PUT 为 `{"config":{}}`

### 日志

- `GET /api/v2/logs/recent`、`/stream`（SSE）、`/history?date=YYYY-MM-DD`，可筛选 `source`、`level`、`trace`
- `GET`/`PUT /api/v2/logs/levels` 用 `{"global":"info","sources":{}}` 部分更新
- `GET`/`PUT /api/v2/logs/message-content` 读写 `{"message_content":true}`

### 调用追踪

[日志双视图、Trace 详情与实时续传](logs.md#追踪查询与实时更新)

### 配置文件

- `GET`/`POST /api/v2/profiles`
- `PATCH`/`DELETE /api/v2/profiles/{id}`
- 指定、插件、平台、工具覆盖见[配置文件路由](../../../../internal/core/manage/profile_api.go)

### 命令策略

`GET`/`PUT` `/api/v2/plugins/{id}/policies`。GET 返回在线或已提交休眠路由、策略与名称覆盖。

命令策略（含插件作用域）只约束命令路由。事件仍按全局禁止、会话访问、配置文件插件开关与路由声明的权限判断。命令策略查询始终为每条命令返回布尔字段 `dynamic_availability`，表示是否登记了 `AvailableWhen`。

命令查询的 `match` 为 `path`、`regex`、`keyword`、`startswith`、`endswith`、`fullmatch` 或 `raw`。正则路由附带 `regex`，文本匹配路由附带 `patterns`，启用忽略大小写时返回 `ignore_case: true`。

### 工具策略

`GET`/`PUT /api/v2/tools/policies`，写 `{"plugin_id":"demo","service":"echo","policy":"deny"}` 或原子批量 `{"items":[…]}`；allow/confirm/deny/inherit，inherit 删除覆盖。

`GET /api/v2/tools/policies` 列出在线及已提交休眠工具声明、当前代次托管操作和已保存覆盖。两类身份可共用 `plugin_id/name` 键。使用 `GET`/`PUT` `/api/v2/profiles/default/tools` 读取或增量更新同一份全局覆盖，`inherit` 删除给定键。

默认配置文件 PUT 与全局批量入口共用条目校验和事务。默认配置文件请求中，同一全局键指定不同策略时，整批返回 400 / `INVALID_ARGUMENT`。其他配置文件分别保存工具与操作策略。

### 会话

`GET /api/v2/plugins/{id}/conversations` 返回摘要；`DELETE /api/v2/plugins/{id}/conversations/{key}` 清除完整不透明键。

### 插件数据

`/api/v2/plugins/{id}/data/` 下的 tables/rows、kv、files、export、clear，见[数据处理器](../../../../internal/core/manage/data_api.go)

### 诊断包

`POST /api/v2/diagnostics`，缺省 `{"since":"24h","logs":true,"settings":true,"components":true,"redact":true}`，返回 no-store ZIP。

<a id="管理会话与迁移到-v2"></a>

## 管理会话

Core 只注册 v2 管理端点。认证路径继续使用 `/api/auth/`。本节的路径省略版本前缀。

### GET `/profiles/assignments`

`sessions` 每项为 `{"session":"tg1:group:-100123","profile":"work"}`，`instances` 映射保留。

### PUT `/profiles/assignments/sessions`

`{"session":"tg1:group:-100123","profile":"work"}`；设 `profile:null` 解除。实例缺省仍向 `/profiles/assignments/instances/{instance}` 提交 `{"profile":"work"}`。

### GET、PUT `/profiles/{id}/session-access`

`{"mode":"deny","sessions":["tg1:group:-100123#45"]}`。

### GET `/chats`

分页返回 `{chats,total}`，以 `session` 为身份，`instance_id` 与 `chat_type` 可用于展示；返回 `adapter_id`（例如 `telegram`），实例从配置移除后仍能得知会话所属平台。

### DELETE `/chats`

`?session=<sid>`；URL 编码完整 sid，Core 在同一事务内解绑并删除目录记录，即使对应实例已从配置移除。

### POST `/debug/adapters/call`

会话调用传 `"to":"tg1:group:-100123#45"`，账号调用传 `"instance":"tg1"`。两者同时出现、同时省略或与操作范围不符时返回 `INVALID_ARGUMENT`。

### POST `/debug/events`

请求 `{"event":<ProtoJSON>}`；回复用 `replies[].session` 表示会话，同时返回解码所需的 `adapter_id` 和 `account_id`。

### CLI 会话指派

CLI 会话指派用 `alonabot profile assign work tg1:group:-100123`，解除用 `alonabot profile unassign tg1:group:-100123`。末参不含冒号时操作实例缺省，例如 `alonabot profile assign work tg1`。

### Adapter 调试调用

调试会话用 `alonabot adapter call <操作> --to 'tg1:group:-100123#45'`。账号操作继续使用 `alonabot adapter call tg1 <操作>`。用 `alonabot adapter actions tg1` 查看操作声明。

SDK 调试客户端的 `debug.Call.To` 为 sid 字符串，`Instance` 仅用于账号。标准操作的 `params` 与返回的 `payload` 保留 ProtoJSON，包括回执的 `Target`。

### 命令菜单

`sdk/command.menu` 继续接收 `instance`，聊天菜单位置写在 `params.menu.scope.chatId`，格式为 `类型:会话ID`，省略话题。

### 独立 Bot 的 HTTP 入口

`adapter.NewBot` 的 `Bot.Handler(token)` 提供 `POST /send`、`GET /operations` 和 `POST /call`。操作列表和调用使用 `contracts/debugapi` 的结构，目录来自已冻结的 Adapter 平台动作。

平台回调保留相对路径，OneBot 11 使用 `/ws/<instance>`，QQ 使用 `/webhook/<instance>`。经 Core 代理时路径另含 `/plugins/<component-id>` 前缀。

使用 `Start(ctx)` 时由宿主挂载 `bot.Handler(token)`。使用 `Run()` 时，若账号由 `Instance` 提供，配置全部来自代码，只有调用了 `Listen(addr, token)` 才开启 HTTP。

QQ webhook 和 OneBot 11 反向 WebSocket 在这种用法下需要 `Listen` 才能接收平台消息。若账号来自工作目录的 `bot.json`，文件可提供监听地址和令牌，`Listen` 可同时覆盖两项。使用文件设置且省略地址时默认监听 `127.0.0.1:8090`。

## 配置文件的会话访问

### 访问判断

在配置文件的「平台与消息」中设置会话访问。Core 按会话单独指定、实例缺省、`default` 的顺序选择配置文件，再应用该配置文件的模式：`all`（缺省）允许所有会话；`allow` 只允许列表中的会话，空列表拒绝全部；`deny` 只拒绝列表中的会话，空列表允许全部。被拒绝的会话不会触发命令或进入 Agent、插件事件处理，Core 也会拒绝发送。

全局会话拒绝也约束入站事件和发送，对同一平台上的所有机器人与话题生效。

### 读取与替换名单

用 `GET`/`PUT /api/v2/profiles/{id}/session-access` 读取或整体替换模式和列表，例如 `{"mode":"allow","sessions":["main:group:-100123#42"]}`。话题与聊天分别匹配。替换前 Core 会校验所有 sid 中的实例已配置，实例可处于停止状态。

每次最多提交 1000 项，重复项只保留第一次。升级展开的长名单完整返回并继续生效，提交超限名单时报出实际项数，原名单保留。省略 `sessions` 或传空数组会清空列表，`all` 模式下列表仍保存，但不参与判断。

<a id="从-v050-升级会话记录"></a>

### 会话记录与类型解析

从 v0.5.0 升级时，Core 在状态库事务中迁移聊天目录、配置文件指派和黑白名单、全局会话拒绝、按钮令牌及命令菜单。SID 形如 `main:group:-100123#42`，消息句柄形如 `main:group:-100123#42/777`。全局会话拒绝仍使用平台作用域，例如 `telegram:group:-100123`。

已知类型取聊天目录或旧 OneBot 11、QQ 的场景前缀。未知类型的配置文件指派和准入条目转成四种类型的记录，保持原有准入范围。根据 Core 告警中的原值核对记录，删除多余项。

未知类型的目录、按钮和菜单使用 `other`。按钮的会话绑定不匹配时视为失效。旧目录的一个聊天只保存了最近观察到的实例，其他实例在下一条消息到达时各自登记。

### 组件配置与业务键

来自 `core.chats` 的组件配置保留原值。SDK 读取基础配置或配置文件覆盖时，组件日志会指出需要重选的字段。

组件作者应处理这些旧值，并自行迁移业务历史、定时任务及缓存中用作键的 SID 或消息句柄。符合 SID 语法的旧 OneBot 11 字符串，例如 `onebot11:group:9`，会按名为 `onebot11` 的实例解析。

## 其他管理约定

### JSON 安装请求

本地 JSON 安装提供 Core 主机上的 `Archive` 路径，身份和来源取自归档内 `plugin.yaml`；在线安装只提供 `Source: "owner/repo"`，Core 从最新 Release API 选择平台归档。可选 `ID` 约束期望身份。

程序包的[协议检查](installation.md#组件协议与升级)失败时，安装、更新和回退在确认前返回 412 / FAILED_PRECONDITION。首次来源信任和同类替换按需确认；后续更新与保留记录重装继续核对来源和身份。

`Package.PublisherKeyID`、`Package.Signed` 保留历史记录含义；新安装及成功更新或重装后分别为空和 false。

### 浏览器上传归档

浏览器对 install/update 端点发送 `multipart/form-data`：必填一个文件 part `archive`；可选文本 `confirm=true|false`；仅 install 可带 `replace=true|false`，仅 update 必填文本 `id`。

文件 part 带 `filename`，文本 part 省略；未知或重复 part、缺文件或更新 ID、错误布尔值和截断请求返回 400 / INVALID_ARGUMENT。

认证先于上传解析；归档流式写入独占临时目录，沿用安装大小与预检限制，调用完成后清理。确认响应为 409 与完整 `affected`，确认后重新上传归档并带 `confirm=true`。预检在修改旧组件前完成，来源绑定不符返回 403 / PERMISSION_DENIED；更新沿用身份、pin 与依赖检查并保留用户数据。

### Pending 编辑

Pending 编辑要求当前 `base_generation`，陈旧编辑为 409。读取时秘密用 `{"$secret_set":true}` 遮盖；只在需要修改处提交新明文，勿提交掩码或 Core 秘密引用。

reload 建立独立受管 SQLite 候选代次，restart 保持 Active；提交后的 OnReady 失败保留新 Active 并进入 Degraded。`GET /api/v2/plugins/{id}/generations` 列出保留代次。开发组件的 update/rollback/uninstall 为 412。

### 会话历史

会话历史使用组件提供的不透明键。将完整键百分号编码为一个路径段，服务端只解码一次，保留斜杠、冒号、反斜杠与点段；键须为 1～256 字节 UTF-8。

### 数据浏览与清理

数据浏览可选择只读保留代次。`/data/clear` 必须带 `{"confirm":true}`，删除可写表行（含 KV）和插件文件，保留表结构、迁移与目录。KV 遵循[存储规则](https://alonabot.github.io/docs/tutorial/storage#键值存储)，键编码为不透明路径段。文件路径保持相对路径，拒绝穿越和符号链接；清理或编辑文件独立于代次回退。

### 休眠策略

休眠使用 `GET`/`PUT /api/v2/core/sleep`、`GET`/`PUT`/`DELETE /api/v2/plugins/{id}/sleep-policy` 及 `GET /api/v2/plugins/{id}/runtime`。

逐插件 PUT 为 `{"policy":"never"}` 或正时长，DELETE 恢复自动策略；读取保持休眠。缺省值、预算和失败行为见[插件休眠](hibernation.md#插件休眠)。

## 更新日志与 WebUI 后台

### Core 更新日志

认证后 `GET /api/v2/core/changelog` 返回 `{"locale":"en-US","entries":[{"version":"0.1.0","markdown":"…"}]}`。

来源为正式 `changelog/v<SemVer>/{en,zh-CN}.md`，排除 unreleased，en 映射 en-US；按 `Accept-Language` 精确或主语言匹配，缺省或未匹配回退英文。条目按 SemVer 倒序，版本无 `v`，未知日期省略 `date`，保留 Markdown。

### 组件更新日志

`GET /api/v2/packages/{id}/changelog` 读取安装包：单文件 CHANGELOG.md 排除 Unreleased，locale 为 en-US；目录形式逐版本按偏好语言精确、规范标签、主语言匹配，最终回退 en-US.md，同级取文件名字典序最小者。未安装或 dev 组件为 404；无正式条目返回 en-US 与空 entries。

### 组件资源与包信息

认证后 `GET /api/v2/packages/{id}/icon` 提供图标，`GET /api/v2/packages/{id}/examples/{path}` 只提供 Active 包引用的配置图片。包列表的 `Name`、`Description`、`Author` 取自包内 `plugin.yaml`，读不到时省略。

### 组件页面加载

组件页面在包的 `pages` 中列出，包含 `path`、`title`，账号配置页面另带 `purpose: "instance_config"`。WebUI 经 `/plugins/{id}` 在沙箱打开页面，账号配置页面在添加或编辑账号的对话框里打开。

WebUI 读取页面 HTML 后统一注入自己选择的公共样式和脚本，再以 `srcDoc` 装载；扩展只引用自身业务资源，通过 `window.AlonaBot` 使用公共 API。相对地址按原页面的有效 `<base>` 解析，页面可通过 `document.baseURI` 读取该地址。

见[页面套件](https://alonabot.github.io/docs/advanced/http#插件页面)与[账号配置页面](https://alonabot.github.io/docs/develop/adapter#账号配置页面)。

### WebUI 后台路由

官方 WebUI 组件包含真实后台进程。认证前缀 `/plugins/alonabot-webui-admin` 下有 `/stats?range=24h|7d|30d`、`/users`、`/store`、`/changelog/seen?component=core`。

`PUT /changelog/seen` 仅接收 `{"component":"core","version":"0.1.0"}`，按 SemVer 单调持久化；GET 返回 `{"version":null}` 或版本。仅复制静态 `dist` 时这些后台路由不可用。

模型、人格、MCP、技能、记忆和任务页面由 Agent 提供，见其 [HTTP 实现](https://github.com/AlonaBot/alonabot-agent/blob/main/internal/agent/pages.go)。

完整现行路由和请求/响应类型由[管理包](../../../../internal/core/manage)维护，[管理集成测试](../../../../tests/e2e/manage_e2e_test.go)通过真实 Core 验证。

## 组件商店

官方 WebUI 将自己的数据保存在其受管 SQLite 中。下列后台路由均相对于 `/plugins/alonabot-webui-admin`，沿用管理认证与 CSRF，响应带 `Cache-Control: no-store`。组件安装与更新仍调用 Core 管理 API。

### 商店索引

使用 `GET /store?source=AlonaBot/plugin-store&mirror=auto&role=plugin&q=&sort=stars&offset=0&limit=9&refresh=false`。

商店读取源仓库 `index` 分支上的 `store.json`，这是该仓库 CI 生成的快照（见 [plugin-store README](https://github.com/AlonaBot/plugin-store#readme)），不逐条调用 GitHub API 或下载归档。

### 读取线路

`mirror` 选择读取线路：`auto`（缺省）同时请求 `https://raw.githubusercontent.com/<source>/index/store.json` 与 `https://cdn.jsdelivr.net/gh/<source>@index/store.json`，取先成功者。

`github` 或 `jsdelivr` 只用对应地址。

https 地址前缀拼在 raw 地址之前（GitHub 加速服务的用法）；其他值返回 400 / INVALID_ARGUMENT。

### 索引条目与请求参数

仓库或角色不合法的条目被丢弃，非 `data:image/` 的图标被去掉。`source` 必须为 `owner/repo`，显式指定非负 `offset` 与正整数 `limit`；role 为空或 plugin/adapter/agent/webui。

### 商店响应

响应包含 `source`、`fetched_at`、`stale`、`items`、`total` 与 `counts`（all 及四种角色）。items 包含 `repo,role,tags,id,name,version`，可选 `description,author,stars,icon_url`；stars 缺省表示未知，0 保持为 0。

默认源为 `AlonaBot/plugin-store`；源列表在浏览器持久化，主动清空后保持空列表。

### 搜索与排序

搜索对 name、description、repo、author 与空格连接的 tags 做不区分大小写的子串匹配，缺失值按空串处理。counts 在搜索后、role 筛选前计算，total 在角色筛选后计算。

默认或空 `sort=stars` 将已知星标数降序排列，未知值随后；`sort=name` 按名称不区分大小写升序，同值保留索引顺序，其他排序值返回 400 / INVALID_ARGUMENT。WebUI 每页显示九张卡片，搜索、角色或排序变化后回到第一页。

### 刷新与快照

`refresh` 仅接受字面量 `true` 或 `false`，空值也返回 400 / INVALID_ARGUMENT。省略或 true 会刷新并持久化完整成功快照；false 且有成功快照时，在快照上搜索、计数、排序与分页，全程无远端请求；无快照时执行首次抓取。快照读取返回 `stale=false` 和原 `fetched_at`。

进入商店、切换源及支持键盘的手动刷新使用 true，搜索、筛选、排序与分页使用 false。

刷新失败保留成功快照和原时间，返回 `stale=true` 及完整错误；无快照的一般失败返回 500 / INTERNAL，源仓库没有 `store.json` 时返回 404 / SOURCE_INDEX_MISSING。

### Release 预览

安装和更新使用的版本检查与 Release 预览通过 Core 的 `GET /api/v2/core/github/release?source=owner/repo` 查询，返回 `repo,version,release_url,markdown,fetched_at`。它与安装共用 GitHub 镜像设置、HTTP 客户端及原始仓库和标签校验，查询失败完整脱敏返回，不使用旧快照。

latest Release 的 404 返回 404 / NOT_FOUND，由 WebUI 的 `getLatestRelease` 映射为 null。链接仅允许 HTTP/HTTPS/mailto，HTML 按文本显示。更新预览使用组件绑定来源，更新后说明来自已安装包内 changelog，已读版本只推进到实际展示的版本。

### 收录检查

收录时，`GET /store/check?repo=owner/repo` 读取最新 Release API 及其首个平台归档，保留持久缓存原状；核对仓库、Release 与资产 URL、标签 SemVer、资产名称和长度，以及包内 manifest 的 ID、版本与来源。

返回 `repo,role,id,name,version,release_url`，可选 description/author，及保持顺序的 manifest `warnings`（空数组也返回）。

响应 repo 取已验证 manifest Source 去掉 `github.com/` 后的规范大小写。Core 安装预检继续检查平台、build-info、资源及归档完整性。仅 latest Release 的 404 映射为 NO_RELEASE；坏资产 404 及其他失败返回 500 / INTERNAL，保留实际错误。

### 提交收录申请

源索引为 `{"version":1,"plugins":[{"repo":"owner/repo","role":"plugin","tags":["utility"]}]}`，tags 可省略。

检查后，用户填写标签，用检查所得规范 repo，在浏览器打开源仓库 `issues/new`，携带 `template=submit-plugin.yml` 以及经 URL 编码的 `repo`、`role`、`tags`、`release_url`，由浏览器提交 GitHub Issue。

### 远端请求与安全上限

WebUI 商店每个远端 HTTP 请求的期限为 20 秒，覆盖响应体；串行请求的总耗时可更长，刷新响应调用方取消。`/store/check` 读取 GitHub API 与 Release 归档，初始 URL 与每次重定向均检查 HTTPS 主机和路径。

安全上限为：商店快照 32 MiB（含内联图标）、元数据 1 MiB、归档 64 MiB、每轮展开 256 MiB（最多两轮）、单文件 128 MiB、每轮 2,048 条、保留的 manifest 256 KiB、保留的图标 1 MiB。超限保留 `exceeds ... bytes/entries` 错误并沿用同样的缓存规则。

当前实现见 [WebUI store.go](https://github.com/AlonaBot/alonabot-webui/blob/main/internal/admin/store.go)。

## Profile 字段批量替换

`core.profile.replace_field` 要求 `ProfileReplaceFieldRequest.admin_grant` 携带当前私有管理页请求的凭证。Core 管理认证通过后，代理签发 `X-Alonabot-Admin-Grant`；插件在 handler 内通过 `web.AdminGrant(r)` 读取并传入，请求返回即注销。

凭证绑定插件与 Session 代次，公开路由和 WebUI 转发均不签发。

### 发布与异步重载

`updated_base` 表示基础配置已通过 Replace 发布，组件将在本次管理页请求结束、凭证注销后异步重载。同一请求内多次替换只触发一次 Reload；重载后对齐原 Pending 草稿的代次与修订，重载或对齐失败的完整错误写入 Core 日志。
