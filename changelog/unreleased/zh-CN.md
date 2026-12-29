# 未发布

### Added

- Adapter 作者可用动作定义的 `Permission(...)` 声明哪些用户能让 Agent 执行该平台动作。管理员在工具策略中设置的 `permissions` 只能进一步收紧。`chat_admin` 等平台权限只在触发消息所在的会话内有效，某个群的管理员不能让 Agent 操作其他群。 ([#560](https://github.com/AlonaBot/AlonaBot/pull/560))
- 插件可在 Core 管理员触发的调用中使用 `packages.Update(ctx, id)`，把已安装的组件更新到最新 GitHub Release。已是最新版本时不重启组件；最新发布版本更低、会影响依赖它的组件，或组件正在处理本次调用时，更新会被拒绝。 ([#560](https://github.com/AlonaBot/AlonaBot/pull/560))
- 插件可用 `p.UpdateConfig(cfg)` 保存自己的基础配置，改动无需重启即可生效。只提交要修改的字段即可，配置文件中的覆盖不受影响。改动需要重启、管理员有尚未应用的修改，或配置已被其他操作更新时，Core 会拒绝保存。 ([#566](https://github.com/AlonaBot/AlonaBot/pull/566))

### Changed

- Agent 默认只能执行只读的平台动作。禁言、踢人、退群等会改动内容的动作，以及未标注副作用的动作，默认改为禁用。已保存的策略不变；升级前没有设置过策略、仍要让 Agent 使用这些动作的管理员，需在 WebUI「配置文件 → 工具」中启用。只设置过用户权限、没有设置执行策略的动作也需启用。插件直接调用平台动作不受影响。 ([#560](https://github.com/AlonaBot/AlonaBot/pull/560))
- 管理员为平台动作设置的 `permissions` 含平台权限时，也只在触发消息所在的会话内有效。 ([#560](https://github.com/AlonaBot/AlonaBot/pull/560))
- 在配置文件中关闭 Agent 后，其他插件也无法代该配置下的会话调用 Agent。配合支持此开关的 Agent，管理员可用 `/agent on` 恢复。 ([#564](https://github.com/AlonaBot/AlonaBot/pull/564))
- **用量接口不兼容变更**：`GET /api/v1/usage` 默认只返回合计 `totals`，不再返回 `models`、`users`、`chats`、`plugins` 和 `keys`。需要时间趋势时传 `bucket`；需要分组时传 `group_by`（`model`、`user`、`chat`、`plugin`、`key`，多个用逗号分隔），结果改从 `groups` 读取。直接调用该接口的客户端需要调整。旧版 WebUI 的用量排行会为空，需更新到支持新响应的版本。 ([#581](https://github.com/AlonaBot/AlonaBot/pull/581))
- **配置文件列表不兼容变更**：`GET /api/v1/profiles` 和 `alonabot profile list` 不再返回会话数 `sessions`，客户端需移除对该字段的依赖。插件查询配置文件时仍可取得会话数。 ([#581](https://github.com/AlonaBot/AlonaBot/pull/581))
- 配置文件的 `color` 不再限于八种预设颜色，可以留空或填写最多 32 个字符。读取该字段的客户端需处理空值和未知颜色。 ([#581](https://github.com/AlonaBot/AlonaBot/pull/581))
- **SDK 类型改名**：`agent.StepKind`、`agent.EventKind` 和 `message.SourceKind` 分别改名为 `agent.StepPhase`、`agent.EventName` 和 `message.EventSource`。代码中直接写出这些类型名的组件作者需要改用新名称。常量、字段和 JSON 值不变。 ([#589](https://github.com/AlonaBot/AlonaBot/pull/589))
