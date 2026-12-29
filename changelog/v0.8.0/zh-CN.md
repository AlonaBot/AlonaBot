## [0.8.0] - 2026-12-29

升级前请停止 Core 并备份数据目录。首次启动会将旧的组件字段覆盖迁移为配置方案。更新仍使用 `Raw` 的插件。为默认配置文件绑定带覆盖值的命名方案前，确认对应组件已升级到新版 SDK。详见[升级指南](https://github.com/AlonaBot/AlonaBot/blob/v0.8.0/docs/upgrading/upgrade-v0.8.md)。

### Added

- Adapter 作者可用动作定义的 `Permission(...)` 声明哪些用户能让 Agent 执行该平台动作。管理员在工具策略中设置的 `permissions` 只能进一步收紧。`chat_admin` 等平台权限只在触发消息所在的会话内有效，某个群的管理员不能让 Agent 操作其他群。 ([#560](https://github.com/AlonaBot/AlonaBot/pull/560))
- 插件可在 Core 管理员触发的调用中使用 `packages.Update(ctx, id)`，把已安装的组件更新到最新 GitHub Release。已是最新版本时不重启组件；最新发布版本更低、会影响依赖它的组件，或组件正在处理本次调用时，更新会被拒绝。 ([#560](https://github.com/AlonaBot/AlonaBot/pull/560))
- 插件可用 `p.UpdateConfig(c).Set("limit", 50).Apply()` 保存当前方案的配置。省略 `c` 时写入基础配置。若遇到 `*config.SyncError`，重试前请检查 `ChangedPaths` 中已提交的字段。 ([#566](https://github.com/AlonaBot/AlonaBot/pull/566), [#592](https://github.com/AlonaBot/AlonaBot/pull/592))
- 多个配置文件可以共享同一组件的配置方案。编辑前可查看引用方。想单独调整一个配置文件时，复制方案并绑定副本。 ([#592](https://github.com/AlonaBot/AlonaBot/pull/592))
- 管理员可查询日志、追踪库和构建缓存的磁盘占用，并分别清理。清理追踪时会保留运行中的调用。 ([#573](https://github.com/AlonaBot/AlonaBot/pull/573))
- Adapter 作者可用 `ChatTypes(...)` 限定会话动作适用的聊天类型，例如只用于群聊。在其他类型的聊天中，Core 会拒绝执行该动作，Agent 也不会看到它。不声明时不限制。 ([#561](https://github.com/AlonaBot/AlonaBot/pull/561))
- 管理员可用 `POST /api/v1/plugins/{id}/wake` 唤醒休眠的组件。组件已在运行时直接返回成功，未启用时返回 412。 ([#561](https://github.com/AlonaBot/AlonaBot/pull/561))
- 插件向 Agent 提示词注入文本时，可用 `InjectionChange.Position` 指定位置：默认的 `hook.System` 放进系统提示，`hook.Turn` 放在当前输入之后，`hook.RequestEnd` 放在最新的工具结果之后。经常变化的资料放在后两处，系统提示保持不变，模型服务可以继续复用缓存。后两处需要 Agent 支持，插件可用 `Meta.InjectionPositions` 判断；不支持时，SDK 返回 `FailedPrecondition`。 ([#565](https://github.com/AlonaBot/AlonaBot/pull/565))
- 官方 Docker 镜像预装了 Shell 以及 Python、Node.js、uv、git、curl、ripgrep、jq、sqlite3 等常用程序，Agent 的 `Shell` 工具、技能脚本和 stdio MCP 可以直接使用。用 pip、npm 和 uv 安装的程序保存在 `/data/.local`，更新镜像后保留。镜像体积因此增大。更新后，管理员可以让 Agent 在容器内执行命令并读写 `/data`，其中包括管理 token。不需要时，请在 WebUI 的工具设置中禁用 `agent/shell`。 ([#558](https://github.com/AlonaBot/AlonaBot/pull/558), [#570](https://github.com/AlonaBot/AlonaBot/pull/570))

### Changed

- **组件绑定接口不兼容变更**：`GET /api/v1/profiles/{id}/plugins` 仅返回 `plugin_id`、`enabled` 和 `preset_id`。请从组件配置的 Schema 读取可覆盖字段，从 `GET /api/v1/plugins/{plugin_id}/presets` 读取覆盖值和失效项。 ([#592](https://github.com/AlonaBot/AlonaBot/pull/592))
- Agent 默认只能执行只读的平台动作。禁言、踢人、退群等会改动内容的动作，以及未标注副作用的动作，默认改为禁用。已保存的策略不变；升级前没有设置过策略、仍要让 Agent 使用这些动作的管理员，需在 WebUI「配置文件 → 工具」中启用。只设置过用户权限、没有设置执行策略的动作也需启用。插件直接调用平台动作不受影响。 ([#560](https://github.com/AlonaBot/AlonaBot/pull/560))
- 管理员为平台动作设置的 `permissions` 含平台权限时，也只在触发消息所在的会话内有效。 ([#560](https://github.com/AlonaBot/AlonaBot/pull/560))
- 在配置文件中关闭 Agent 后，其他插件也无法代该配置下的会话调用 Agent。配合支持此开关的 Agent，管理员可用 `/agent on` 恢复。 ([#564](https://github.com/AlonaBot/AlonaBot/pull/564))
- **用量接口不兼容变更**：`GET /api/v1/usage` 默认只返回合计 `totals`，不再返回 `models`、`users`、`chats`、`plugins` 和 `keys`。需要时间趋势时传 `bucket`；需要分组时传 `group_by`（`model`、`user`、`chat`、`plugin`、`key`，多个用逗号分隔），结果改从 `groups` 读取。直接调用该接口的客户端需要调整。旧版 WebUI 的用量排行会为空，需更新到支持新响应的版本。 ([#581](https://github.com/AlonaBot/AlonaBot/pull/581))
- **配置文件列表不兼容变更**：`GET /api/v1/profiles` 和 `alonabot profile list` 不再返回会话数 `sessions`，客户端需移除对该字段的依赖。插件查询配置文件时仍可取得会话数。 ([#581](https://github.com/AlonaBot/AlonaBot/pull/581))
- 配置文件的 `color` 不再限于八种预设颜色，可以留空或填写最多 32 个字符。读取该字段的客户端需处理空值和未知颜色。 ([#581](https://github.com/AlonaBot/AlonaBot/pull/581))
- **SDK 类型改名**：`agent.StepKind`、`agent.EventKind` 和 `message.SourceKind` 分别改名为 `agent.StepPhase`、`agent.EventName` 和 `message.EventSource`。代码中直接写出这些类型名的组件作者需要改用新名称。常量、字段和 JSON 值不变。 ([#589](https://github.com/AlonaBot/AlonaBot/pull/589))
- **SDK 不兼容变更**：注册 Agent 钩子改用按阶段命名的方法，移除 `AgentHook`、`AgentObserver`，以及 `sdk/agent/hook` 和 `sdk/agent/hook/compact` 中的阶段函数。例如 `p.AgentHook(hook.BeforeRequest, "notes")` 改为 `p.BeforeAgentRequest().ID("notes")`，`p.AgentObserver(hook.AfterRun, "audit")` 改为 `p.AfterAgentRun().ID("audit")`。同一阶段只注册一个钩子时可以省略 `.ID(...)`。全部方法见 [Agent 钩子](https://alonabot.github.io/docs/advanced/agent-hooks)。已编译的组件可以继续使用。 ([#571](https://github.com/AlonaBot/AlonaBot/pull/571))
- **SDK 不兼容变更**：`PreEvent`、`sdk.PreEventContext` 和 `sdk.AccountPreEventContext` 改名为 `BeforeEvent`、`sdk.BeforeEventContext` 和 `sdk.AccountBeforeEventContext`。 ([#571](https://github.com/AlonaBot/AlonaBot/pull/571))
- **SDK 不兼容变更**：声明广播主题改用 `pubsub.New[T](name)`，返回类型改名为 `pubsub.Topic[T]`，替代原来的 `pubsub.Topic[T](name)` 和 `pubsub.Event[T]`。 ([#571](https://github.com/AlonaBot/AlonaBot/pull/571))
- Agent 处理聊天消息时，只能对收到这条消息的平台账号执行平台动作，不能再操作其他平台或账号。定时任务和插件直接调用平台动作不受影响。 ([#561](https://github.com/AlonaBot/AlonaBot/pull/561))
- 平台设置中的自动提及、引用和前缀现在只用于命令的第一条回复。Agent 在普通对话中的回答，以及插件处理消息事件时的回复，不再自动添加这些内容。组件用新版 SDK 重新构建后，`c.Stream` 的输出也不再添加。插件需要时，可在 `send.Options` 中设置 `Mention` 或 `Quote`。长消息仍按平台设置合并转发；使用 `c.Send` 的插件可用新增的 `ForwardConfig` 启用这项设置。 ([#567](https://github.com/AlonaBot/AlonaBot/pull/567))
- 向不支持 Markdown 的平台（例如 OneBot 11）发送或编辑 `message.Markdown` 时，Core 会自动改为纯文本，不再返回 `Unsupported`，插件无需单独处理。纯文本中的标题和引用不再带 `#`、`>` 标记。在支持 Markdown 的平台上，含图片或原始 HTML 的内容仍会被拒绝。 ([#562](https://github.com/AlonaBot/AlonaBot/pull/562))
- 从源码安装组件时，如果 `PATH` 中有 Go 1.21 或更新版本，Core 会直接使用它和已有的构建缓存，不再另外下载 Go。`GET /api/v1/core/build-environment` 新增 `go_source`，说明使用的是本机的 Go 还是 Core 下载的 Go。 ([#559](https://github.com/AlonaBot/AlonaBot/pull/559))
- 日志更容易看出涉及的对象：账号启动、断开和重连时会记录平台、实例和账号，消息摘要会标明发送消息的插件和消息 ID，按钮点击会标明处理它的插件。组件用新版 SDK 重新构建后，受管 SQLite 的慢查询日志会直接显示耗时。依赖日志正文或级别的告警规则需要调整。 ([#568](https://github.com/AlonaBot/AlonaBot/pull/568))
- Docker 镜像中的主程序从 `/alonabot` 移到 `/opt/alonabot/alonabot`。直接写了旧路径的 `entrypoint` 或脚本需要改为 `alonabot`。 ([#570](https://github.com/AlonaBot/AlonaBot/pull/570))
- 对于以独立进程运行的开发组件，`GET /api/v1/plugins/{id}/sleep-policy` 返回的不可休眠原因由 `in_process` 改为 `development`。读取该字段的客户端需要识别新值。 ([#561](https://github.com/AlonaBot/AlonaBot/pull/561))
- `alonabot init --role agent` 现在生成 Agent 专用的入口文件 `agent.go`，不再使用插件模板。 ([#561](https://github.com/AlonaBot/AlonaBot/pull/561))

### Removed

- **管理权限变化**：Core 移除了直接查看密钥的开关和 `/api/v1/core/secret-reveal` 接口。所有已登录的管理会话都可读取已保存的密钥，即使旧配置中 `direct_secret_reveal` 为 `false`。管理客户端请用空请求体调用原有的 `POST` 读取接口，无需再次输入管理令牌。
- Core 已移除 `Plugin.Raw()` 和 `SubPlugin.Raw()`。仍注册 Raw 路由的旧插件会启动失败。请升级 SDK，改用 `OnMessage()`，在事件路由上明确设置权限和优先级后重新构建。要跳过已消费的命令和文本匹配，可加上 `.Rule(rule.NotCommand())`。 ([#591](https://github.com/AlonaBot/AlonaBot/pull/591))

### Fixed

- 使用 v0.7.0 泛型 Agent 钩子的组件可以再次从源码安装。安装预览现在显示组件作者和说明。 ([#573](https://github.com/AlonaBot/AlonaBot/pull/573))
- WebUI 首页的命令触发次数和热门插件只统计路径命令与文本匹配。普通消息事件不计入命令调用，也不产生 `command.invoked` 事件。已保存的旧计数不会改写。 ([#557](https://github.com/AlonaBot/AlonaBot/pull/557))
