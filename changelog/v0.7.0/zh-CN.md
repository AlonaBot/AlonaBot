## [0.7.0] - 2026-12-26

本版本将组件协议升至 3.0，管理接口改用 `/api/v1`，并重组了 SDK。旧协议的组件不会启动，Core 和组件需要一起更新：

1. 停止 Core，备份数据目录。用不带参数的 `alonabot` 启动的服务，先改为 `alonabot run`。
2. 更新 Core 后，先更新 WebUI：执行 `alonabot plugin update alonabot-webui-admin --yes`。Docker 部署拉取新镜像后，执行 `docker compose exec alonabot alonabot plugin update alonabot-webui-admin --yes --data-dir /data`。更新前首页会提示 WebUI 不兼容。
3. 在 WebUI 中更新其余 Adapter、插件和 Agent。随附组件的配置和数据会保留。

组件作者请按[升级说明](https://github.com/AlonaBot/AlonaBot/blob/v0.7.0/docs/agent/development/upgrade-v0.7.md)修改源码并重新构建。

### Added

- 全局工具策略支持按用户权限收紧调用门槛。管理员可通过 `PUT /api/v1/tools/policies` 为任意插件工具、托管操作（含内置工具与 MCP）及平台动作设置全局 `permissions`（如 `admin`、`chat_admin` 或平台扩展权限），以 AND 叠加在组件声明之上，不放宽组件原有保护；无用户上下文的后台调用在存在用户权限限制时会被拒绝。`GET /api/v1/tools/policies` 同步返回 `permissions`、`declared_permission` 与 `effective_permission`。 ([#555](https://github.com/AlonaBot/AlonaBot/pull/555))
- 新增 `PUT /api/v1/commands/policies`，支持原子批量修改跨组件的命令权限与启用状态覆盖；`GET /api/v1/usage` 新增 `bucket=month` 按自然月聚合粒度。 ([#555](https://github.com/AlonaBot/AlonaBot/pull/555))
- `GET /api/v1/core/telemetry` 支持用 `since` 只获取新增历史点。`GET /api/v1/logs/history` 支持用 `from` 和 `to` 查询含首尾两天的日志。 ([#550](https://github.com/AlonaBot/AlonaBot/pull/550))
- 管理客户端可一次查询所有已安装组件的 GitHub 最新版本，按仓库获取结果或错误。批量查询与单仓库发布预览共用 10 分钟缓存并合并相同并发查询。Core 支持配置 GitHub API 令牌，令牌只发送到官方 API，发布预览和组件安装、更新遇到限流或令牌无效时会返回对应的管理错误。Core 自更新在更新状态中记录失败原因。 ([#551](https://github.com/AlonaBot/AlonaBot/pull/551))
- 管理客户端可通过 `GET /api/v1/commands/policies` 一次读取全部已安装组件的命令策略。组件配置、单个和批量命令策略均支持 `ETag` 验证，内容未变时返回 `304`。 ([#549](https://github.com/AlonaBot/AlonaBot/pull/549))
- 已直接交付结果的工具可调用 `ToolContext.Terminate()` 请求结束本轮。工具成功后，调用方可读取 `tool.Result.Terminate` 决定是否继续请求模型。 ([#543](https://github.com/AlonaBot/AlonaBot/pull/543))
- 插件可通过配套 Agent 改写一次性响应和流式正文、拦截工具调用或修改参数，以及改写模型看到的工具结果。`BeforeToolCall` 可在拦截时要求立即结束本轮。 ([#543](https://github.com/AlonaBot/AlonaBot/pull/543))
- 管理员可按 Profile 开启 `reply.command_denied`。用户带前缀输入静态路径命令时，Core 会在原会话提示权限不足或命令、插件已停用。默认关闭。 ([#531](https://github.com/AlonaBot/AlonaBot/pull/531))
- 清单新增 `platforms` 和 `adapters`，分别控制打包与运行平台、提供适配器选装和版本建议。管理员可通过 `POST /api/v1/packages/install/preview` 查看安装目标。 ([#492](https://github.com/AlonaBot/AlonaBot/pull/492))
- 插件作者可通过 `sdk/ai/speech`、`sdk/ai/rerank` 和 `sdk/ai/decide` 转写语音、合成语音、按相关性重排文档，并对同一段内容提出是非题、选择题和评分题。四项服务均需指定模型并安装支持相应服务的配套 Agent。 ([#508](https://github.com/AlonaBot/AlonaBot/pull/508))
- 插件作者可用 `jsonschema` 描述工具参数，用 `enum:"add,patch,remove"` 等标签限定可选值。使用新版 CLI 重新构建插件，普通 Go 构建则升级 SDK 后重新构建。模型可在工具定义中看到说明和可选值，列表外的值会在调用处理函数前被拒绝。 ([#503](https://github.com/AlonaBot/AlonaBot/pull/503))
- Core 新增实时任务管理：管理端提供 `GET /api/v1/execution/tasks`、任务取消和工具确认审批接口；Core 动态通过当前在任的任意 `RoleAgent` JSON RPC 查询和取消任务，确认审批与平台按钮共用原子状态，并记录管理员审计结果。 ([#491](https://github.com/AlonaBot/AlonaBot/pull/491), [#556](https://github.com/AlonaBot/AlonaBot/pull/556))
- Core 接收任意在任已安装组件按契约上报的执行记录，管理员可按 `trace_id` 查询详情。管理员可通过 `GET/PUT /api/v1/logs/execution-settings` 分组开关采集、设置执行信息、正文和媒体预览的保留天数；模型请求用量独立保存，可通过 `GET /api/v1/usage` 按时间、用户、会话、插件、供应商和模型统计，任意在任已安装组件可在活跃父调用内查询请求者本人的用量。SDK 的 `llm.Response` 和 `agent.RunResult` 新增可选的推理及缓存读写 Token 计数。 ([#488](https://github.com/AlonaBot/AlonaBot/pull/488), [#490](https://github.com/AlonaBot/AlonaBot/pull/490), [#556](https://github.com/AlonaBot/AlonaBot/pull/556))
- 管理员可开关渲染服务、查询后端能力并试渲染预览图。新安装默认关闭。组件可用 `render.Available` 查询受限渲染能力，使用 `render.Request.Restricted` 渲染模型内容。 ([#486](https://github.com/AlonaBot/AlonaBot/pull/486))
- 插件可通过 `slider.range` 声明整数或浮点数区间，也可声明 `date`、`time` 和 `datetime` 字段。Core 校验区间边界和日期时间格式，SDK 提供对应的类型化读取方法。 ([#471](https://github.com/AlonaBot/AlonaBot/pull/471))
- 插件可通过 `Visible()` 声明工具常驻可见，或通过 `Visible(check)` 按当前调用身份判断。`sdk/visible` 提供私聊、群聊、权限和来源平台判断，可用 `Any` 组合多种判断，或在 `Has` 内用 `And` 组合权限。配套 Agent 可根据 `tool.List` 返回的 `Info.AlwaysVisible` 直接向模型提供完整工具定义。 ([#468](https://github.com/AlonaBot/AlonaBot/pull/468))
- SDK 新增 `agent.GetContext`，返回的 `agent.Context` 包含人格、对话历史和模型信息。调用需要 Agent 提供 `@agent/agent.context` 服务。 ([#459](https://github.com/AlonaBot/AlonaBot/pull/459))
- 插件可通过 `turn.Run` 发起自动交付的对话，按 ID 重新关联轮次、查询结果、订阅实时事件、取消或追加输入。`BeforeRun` 通过 `RunPatch.Skip` 跳过轮次时，Agent 保持沉默，本轮消息不写入历史，`AfterRun` 收到的 `RunOutcome.Skipped` 为 `true`。这些接口需要配套 Agent 支持。 ([#460](https://github.com/AlonaBot/AlonaBot/pull/460))
- 插件可在 `llm.Generate`、`agent.Run` 及其流式调用中附带媒体。SDK 自动向当前 `@agent` 授予读取权限，媒体处理需要配套 Agent 支持。 ([#455](https://github.com/AlonaBot/AlonaBot/pull/455))
- 插件可注册 `compact.Before` 追加摘要保留重点，或用 `compact.After` 观察已发布的压缩结果。派发由配套 Agent 实现。 ([#455](https://github.com/AlonaBot/AlonaBot/pull/455))
- 路径命令可通过 `AvailableWhen` 根据当前业务状态决定是否在命令目录中显示，执行前会再次判断。平台自动菜单跳过这类命令，管理接口的命令策略返回 `dynamic_availability`。 ([#458](https://github.com/AlonaBot/AlonaBot/pull/458))
- `llm.Request` 新增 `Fallback`。插件显式指定 `Model` 时，配套 Agent 默认只调用该模型；设为 `true` 才在失败后继续尝试 Agent 的回退模型。未指定模型时照常使用回退链。该字段同样适用于 `agent.Run`。 ([#469](https://github.com/AlonaBot/AlonaBot/pull/469))
- 普通 RPC 回调可调用 `RPCContext.Continue` 先返回结果，再在延续回调中完成后台工作。回调沿用调用方的可信身份，其中的工具调用、授权、确认和发送与原调用一致。定时任务等不带会话的调用同样可以延续，但回调不能回复默认会话或 `Wait`，需要用户权限或确认的工具会被拒绝。异步交付结果的服务应与调用方约定由谁发送最终消息。 ([#481](https://github.com/AlonaBot/AlonaBot/pull/481))
- CLI 新增 Core 生命周期与自更新根命令：`alonabot status`、`alonabot update [version]`（支持 `--status` 与 `--wait`）、`alonabot restart` 和 `alonabot shutdown --yes`。 ([#514](https://github.com/AlonaBot/AlonaBot/pull/514))
- 交互终端下的 `alonabot run --console` 与 `embedded.New().Console().Run()` 新增紧凑就绪摘要、对话排版与 ANSI 16 色主题，完整渲染全部 9 种富文本实体、多行按钮布局、媒体卡片与引用预览，并保持非 TTY 纯文本输出与 `NO_COLOR` 兼容。 ([#514](https://github.com/AlonaBot/AlonaBot/pull/514))
- 整合镜像新增预装官方插件 Web Search，为 Agent 提供网页搜索工具。搜索默认关闭，在插件配置中开启并填写供应商 API Key 或 SearXNG 地址后可用。只对首次启动的新部署生效，已有部署可从插件商店安装。 ([#518](https://github.com/AlonaBot/AlonaBot/pull/518))
- 管理员可通过 `POST /api/v1/plugins/{id}/suspend` 让空闲的插件或 Agent 立即休眠，全局休眠模式为 `always_on` 时同样可用。组件忙碌时请求被拒绝，进行中的工作不受影响。`GET /api/v1/plugins/{id}/sleep-policy` 新增 `suspension`，返回手动休眠的资格、不可用原因与常驻路由警告。 ([#511](https://github.com/AlonaBot/AlonaBot/pull/511))
- 管理员可开启「直接查看密钥」（`core_config.json` 的 `direct_secret_reveal`，默认关闭），读取已保存的秘密时不再每次提交管理令牌。开启时须验证一次令牌。账号配置和渲染服务令牌新增原值读取接口。 ([#517](https://github.com/AlonaBot/AlonaBot/pull/517))
- 聊天平台断开后，账号状态显示为 `reconnecting` 并附上原因，恢复后变回 `running`。此前一直显示在线。Adapter 作者可用 `core.ReportConnection` 上报断线和恢复，未接入的 Adapter 表现不变。 ([#522](https://github.com/AlonaBot/AlonaBot/pull/522))
- 账号启动时连不上聊天平台，会显示 `reconnecting` 并自动重试，平台恢复后上线。此前直接变为 `failed`，只能等平台恢复后手动启动，重启 Core 或升级 Adapter 时也会遇到。凭据或配置错误仍为 `failed`。Adapter 的 `Start` 需要返回 `errcode.Unavailable` 才会重试，启动超时同样重试。 ([#522](https://github.com/AlonaBot/AlonaBot/pull/522))
- 插件和 Adapter 可用 `Config().Bind(&settings)` 把配置一次读入结构体，也可用 `limits.daily` 这样的路径读取嵌套字段。 ([#479](https://github.com/AlonaBot/AlonaBot/pull/479))
- 用户在工具等待确认时改变主意，配套 Agent 可让旧的确认失效。已经开始执行的工具照常完成。 ([#489](https://github.com/AlonaBot/AlonaBot/pull/489))
- `GET /api/v1/logs/query` 新增 `hide_idle_jobs`，设为 `true` 时不返回没有产生任何操作或日志的周期任务。 ([#539](https://github.com/AlonaBot/AlonaBot/pull/539))

### Changed

- 解除执行记录、模型用量与实时任务接口对官方 Agent 组件 ID 的硬编码限制：任意在任已安装组件均可在活跃父调用内通过 `core.agent.execution` 与 `core.agent.usage` 上报执行/模型用量及查询当前请求者本人用量；管理端实时任务接口动态对接任意在任 `RoleAgent`；Broker 移除对任务管理服务的硬编码拦截，交由目标路由自身权限声明控制。 ([#556](https://github.com/AlonaBot/AlonaBot/pull/556))
- 全局休眠模式（`sleep.mode`）缺省值由 `always_on` 改为 `component_idle`（默认空闲时长保持 `15m`）。新部署或未显式写入 `sleep.mode` 的配置将默认启用空闲插件自动休眠；已有 `core_config.json` 中显式写有 `always_on` 的部署保持不变。 ([#553](https://github.com/AlonaBot/AlonaBot/pull/553))
- **管理接口不兼容变更**：`GET /api/v1/plugins/{id}/config` 移除 `i18n` 和 `messages`。使用 `GET /api/v1/plugins/resources` 一次读取全部组件的所有语言译文和配置表单，由客户端选择语言并补齐英文；也可通过 `GET /api/v1/plugins/{id}/i18n` 和 `Accept-Language` 读取单个组件的一种语言。 ([#549](https://github.com/AlonaBot/AlonaBot/pull/549))
- **策略键变更**：平台动作的权限键去掉版本号前缀，统一按动作名标识。 ([#548](https://github.com/AlonaBot/AlonaBot/pull/548))
- 浏览器接受 gzip 时，Core 会压缩 WebUI 的 HTML、JavaScript、CSS 等文本资源，减少下载量。 ([#550](https://github.com/AlonaBot/AlonaBot/pull/550))
- **组件协议升级至 3.0**：使用协议 2 的插件、Adapter、Agent 和带后台进程的 WebUI 需要更新到配套版本，否则不会启动，数据保留。Adapter 作者改用 `adapter.New(...).Use(...)` 建立入口，并用类型化定义登记平台动作和消息片段。见[升级到组件协议 3.0](https://github.com/AlonaBot/AlonaBot/blob/v0.7.0/docs/agent/development/upgrade-component-protocol-3.md)。 ([#480](https://github.com/AlonaBot/AlonaBot/pull/480))
- **管理接口变更**：路径前缀改为 `/api/v1`，WebUI 兼容性检查使用 `admin_api_major: 3`。请更新 WebUI 和管理客户端。Adapter 实例统一按全局实例 ID 访问，使用 `POST /api/v1/instances` 指定安装包创建实例。`PUT /api/v1/instances/{id}` 一次保存已有实例的配置和安装包归属，实例不存在时返回 404。 ([#540](https://github.com/AlonaBot/AlonaBot/pull/540), [#537](https://github.com/AlonaBot/AlonaBot/pull/537))
- **CLI 不兼容变更**：直接运行 `alonabot` 改为输出帮助菜单（启动 Core 请显式执行 `alonabot run`）；顶层运维命令专归 Core；已安装组件管理命令（`list`、`install`、`enable`、`disable`、`restart`、`reload`、`update`、`rollback`、`pin`、`uninstall`、`sleep`）统一移入 `alonabot plugin`（别名 `alonabot component`），`admin-token` 收口为 `alonabot admin token`，`log-level` 收口为 `alonabot logs level`，`sleep-policy` 收口为 `alonabot plugin sleep`。开发命令（`init`、`check`、`build`、`test`、`pack`）保留在顶层并在 `--help` 中独立分组。 ([#514](https://github.com/AlonaBot/AlonaBot/pull/514))
- SDK 路由统一通过 `.Permission` 声明嵌套条件。工具须显式声明调用方，HTTP 默认仅允许本插件页面访问。命令策略分别返回声明树、生效树与覆盖列表。 ([#537](https://github.com/AlonaBot/AlonaBot/pull/537))
- SDK 按职责拆分模型服务、主动对话、压缩钩子、平台菜单和消息格式，模型服务前缀改为 `ai.`。`BeforeRun` 可逐字段修改请求。移除 Goal。请按[升级说明](https://github.com/AlonaBot/AlonaBot/blob/v0.7.0/docs/agent/development/upgrade-v0.7.md)迁移并重新构建组件。 ([#537](https://github.com/AlonaBot/AlonaBot/pull/537))
- **SDK 不兼容变更**：命令移除 `Args`、`Optional`、`RawTail`，固定名称、可选值、默认值和原始尾部改用结构体标签与指针。直接传入 `c` 并使用 `slog`，移除 `c.Context()`、`c.Logger()`。派生协程继承调用日志归属，回调返回后只保留组件来源。 ([#487](https://github.com/AlonaBot/AlonaBot/pull/487))
- **SDK 不兼容变更**：用 `rule.FromAdapterIDs` 替代 `FromAdapters`，实例方法与格式策略取代 `WithCapabilities`。扩展段使用定义的 `Segment`，动作使用 `Call` 或 `CallRaw`，移除 `message.Extension` 和 `CallAction`。 ([#480](https://github.com/AlonaBot/AlonaBot/pull/480), [#487](https://github.com/AlonaBot/AlonaBot/pull/487))
- **SDK 不兼容变更**：`config.Values` 改名为 `config.Config`，移除 `config.Prepare`、`config.Loader` 和 `config.Prepared`。请通过 `Config()` 读取准备好的配置。 ([#473](https://github.com/AlonaBot/AlonaBot/pull/473))
- **SDK 不兼容变更**：普通和流式 RPC 回调的 `*sdk.RPCContext` 不再提供消息收发和平台动作方法。请将结果返回调用方，由调用方处理消息和平台动作。`AgentHook` 和 `AgentObserver` 的回调参数改为 `*sdk.AgentHookContext`。需要平台 ID 时改用新增的只读 `c.AdapterID()`，所有带可信身份的回调上下文均提供。 ([#466](https://github.com/AlonaBot/AlonaBot/pull/466))
- **SDK 不兼容变更**：消息、事件与命令上下文上的 `c.Stream` 返回类型由 `[]*message.SendResult` 改为 `[]message.StreamMessage`。每项按发送顺序描述一条平台消息，包含消息引用、本次生成的全文、平台最后确认的前缀 `Accepted`、最后一次请求结果是否未知 `Unknown`，以及 `Results` 中全部发送和编辑回执。出错时仍返回已产生的条目，无编辑能力平台取消或部分失败时同样保留。`turn.Delivery` 新增 `accepted` 与 `unknown` 字段记录逐条投递状态。 ([#485](https://github.com/AlonaBot/AlonaBot/pull/485))
- **SDK 不兼容变更**：`tool.Invoke` 的返回值由 `json.RawMessage` 改为 `tool.Result`，原结果改读 `result.Content`。新增的 `Deliveries` 列出工具及其派生调用在返回前完成的平台发送回执，工具报错时仍保留。 ([#542](https://github.com/AlonaBot/AlonaBot/pull/542))
- 扩展页面改在 `plugin.yaml` 声明，标题按页面 ID 翻译。组件休眠期间由 Core 直接提供文件。原路由页面和 Adapter 账号设置专用页面需迁移到清单。 ([#537](https://github.com/AlonaBot/AlonaBot/pull/537))
- 停机期间到期的一次性 `at` 任务原先会被丢弃。现在只要组件仍登记对应的处理函数，Core 就会在恢复调度后立即补执行一次，`ScheduledPayload.ScheduledAt` 保留原定时间。周期任务仍跳过错过的轮次。 ([#530](https://github.com/AlonaBot/AlonaBot/pull/530))
- Core 忽略 `adapter_dependencies`。需要提示用户的插件请改用 `adapters`。旧解析器会拒绝新字段，请先升级 Core、商店生成器与 WebUI，再发布带新字段的插件。 ([#492](https://github.com/AlonaBot/AlonaBot/pull/492))
- `GET /api/v1/logs/query` 的 `root_category` 可重复传入，例如 `root_category=event&root_category=command` 同时查询事件和命令调用，不含未分组日志。只传一个值时结果不变。 ([#515](https://github.com/AlonaBot/AlonaBot/pull/515))
- 用新版 CLI 打包的组件默认不含 Go 调试信息，安装包更小。 ([#512](https://github.com/AlonaBot/AlonaBot/pull/512))

### Fixed

- 修复组件配置接口可能返回秘密原值的问题：待应用配置把列表写成单个对象时，以及字段改为秘密后仍留有旧校正记录时，都会遮盖原值。 ([#549](https://github.com/AlonaBot/AlonaBot/pull/549))
- 调用追踪库达到 `log.file.max_total`（默认 1 GiB）后，Core 不再持续占用 CPU 和磁盘；空跑的定时任务不再写入调用记录，升级后首次启动会在后台清理已有的空跑记录并补建索引。 ([#552](https://github.com/AlonaBot/AlonaBot/pull/552))
- 组件需要手动迁移时，管理 API 现在返回 `NEEDS_MANUAL_MIGRATION`，HTTP 状态仍为 412。客户端可直接按错误码判断。 ([#536](https://github.com/AlonaBot/AlonaBot/pull/536))
- 定时任务等长时间运行的处理函数发送大图片、视频、文件或平台专有格式的消息时，不再固定在 30 秒后超时，而是使用处理函数剩余的时间。此前网络较慢时，较大的视频总是发送失败。插件需用新版 SDK 重新构建。 ([#533](https://github.com/AlonaBot/AlonaBot/pull/533))
- Core 不再限制命令说明的长度，改由各平台适配器处理。此前只要有一条说明超过 256 个字符，整份自动菜单就会停止更新。更新 Telegram 适配器后，菜单会缩短过长的说明，帮助中保留完整内容。 ([#534](https://github.com/AlonaBot/AlonaBot/pull/534))
- 修复了保存配置触发组件重载时，紧接着发送的命令或消息可能没有回应的问题。例如，用 `/provider` 切换模型后立即发送的 `/new` 会等组件就绪后再执行。 ([#527](https://github.com/AlonaBot/AlonaBot/pull/527))
- 同一用户在同一会话和话题中连发的消息按 Core 接纳顺序逐条分发。等待前一条消息处理完毕的时间不再占用下一条消息的处理期限。 ([#526](https://github.com/AlonaBot/AlonaBot/pull/526))
- 组件因配置错误启动失败，或已被停用时，现在可以直接修改并保存配置。启动失败的组件会用新配置重新启动，仍失败时返回具体原因；已停用的组件在下次启用时使用新配置。此前两种情况都无法保存，只能改动数据文件才能恢复。 ([#525](https://github.com/AlonaBot/AlonaBot/pull/525))
- 日志页的「调用」视图现在可按列表标题中的用户消息、步骤名称和模型名搜索。每次调用只显示一次，正文过期后仍可按保留的模型名搜索。 ([#528](https://github.com/AlonaBot/AlonaBot/pull/528))
- 从源码安装或更新组件时，Core 直接下载源码归档，GitHub API 匿名请求额度用尽也能继续构建。若分支与标签同名且名称不符合 SemVer，请将 `Ref` 写成 `refs/heads/<名称>` 或 `refs/tags/<名称>`。 ([#510](https://github.com/AlonaBot/AlonaBot/pull/510))
- 保存插件配置后返回的空密钥与再次读取时写法一致。此前配置中有留空的密钥时，WebUI 会误报配置已被他人修改，修改停在待应用状态。 ([#517](https://github.com/AlonaBot/AlonaBot/pull/517))
- `GET /api/v1/execution/tasks` 现在返回任务的 `trace_id`。此前该字段始终为空，管理界面无法把进行中的任务与它的确认请求和调用记录对应起来，从管理端取消任务也不会记入调用记录。 ([#516](https://github.com/AlonaBot/AlonaBot/pull/516))
- 在 WebUI 删除模型供应商或换成其他类型后，配置能正常应用。此前新供应商会混入同一位置旧供应商的密钥，应用配置总是失败。已处于这种状态的配置重新保存一次即可恢复。 ([#520](https://github.com/AlonaBot/AlonaBot/pull/520))
- 组件首次启用前保存的配置现在会在启用时生效。此前保存成功，但启用后全部恢复默认值。 ([#520](https://github.com/AlonaBot/AlonaBot/pull/520))
- 启动失败的账号现在可以停用，停用后重启适配器也不会再自动连接，重启 Core 后恢复启用。此前会报 `adapter instance is not running`，只能修好配置或删除账号。 ([#521](https://github.com/AlonaBot/AlonaBot/pull/521))
- 没有创建过数据库的插件也能导出数据，归档只含数据文件。此前返回 404，错误信息还带有服务器上的文件路径。 ([#521](https://github.com/AlonaBot/AlonaBot/pull/521))
- 账号启动失败的错误信息不再重复错误码。 ([#521](https://github.com/AlonaBot/AlonaBot/pull/521))
- 用 `--listen` 换端口时，`base_url` 若指向本机同一端口，会在本次运行中一起改变，启动日志和媒体链接因此使用实际端口。指向反向代理的地址不变。 ([#521](https://github.com/AlonaBot/AlonaBot/pull/521))
- 配置声明同时写了 `required` 和 `condition` 的字段，只在条件成立时要求填写。适配器作者可据此标注只在某种模式下必填的字段。 ([#521](https://github.com/AlonaBot/AlonaBot/pull/521))
- 命令名含中文等平台菜单不支持的字符时，只有该命令不进入 Telegram 命令菜单，命令仍可正常调用。此前整个账号的菜单都会停止更新。 ([#523](https://github.com/AlonaBot/AlonaBot/pull/523))
- 同一适配器下有多个账号配置出错时，现在可以逐个修复并保存，此前会因其他账号仍有问题而拒绝。保存配置也不再取消手动停用，适配器重启后账号保持停用。 ([#538](https://github.com/AlonaBot/AlonaBot/pull/538))
- 组件首次启用前，读取配置会返回缺省值。此前返回空配置，WebUI 不显示缺省值，依赖缺省值才出现的必填项也看不到。 ([#541](https://github.com/AlonaBot/AlonaBot/pull/541))
- 旧版没有数据库的组件，现在可以更新到首次使用数据库的版本，原有配置保留。保留数据卸载后再安装新版，也能正常启用。此前两种操作都会报 `unable to open database file`。 ([#544](https://github.com/AlonaBot/AlonaBot/pull/544))
- 扩展包列表打开更快。此前每次请求都会解压全部随附安装包。 ([#539](https://github.com/AlonaBot/AlonaBot/pull/539))
- Windows 上的组件现在可以运行 `python`、`git` 等命令，也能使用 `~`。此前组件缺少系统查找命令所需的环境变量，会提示找不到命令。 ([#546](https://github.com/AlonaBot/AlonaBot/pull/546))

[0.7.0]: https://github.com/AlonaBot/AlonaBot/releases/tag/v0.7.0
