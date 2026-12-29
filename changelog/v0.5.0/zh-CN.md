## [0.5.0] - 2026-11-30

### Added

- 管理 API 支持查询 Core 生命周期能力、优雅重启和停机，以及在线下载、校验并原子替换 Core，更新前保留 `.bak` 备份。运维端先查询 `GET /api/v1/core/lifecycle`，按返回的能力调用重启、停机或自更新端点；容器通过更新镜像升级，Windows 在宿主机更新发行归档，开发构建和开发组件模式关闭自更新。 ([#352](https://github.com/AlonaBot/AlonaBot/pull/352))
- `GET /api/v1/core/telemetry?window=5m|15m|30m` 提供宿主机摘要、Core 与各组件进程树的 CPU、常驻内存和运行时长，以及按角色汇总和最近 30 分钟的采样历史（仅保存在内存），便于定位资源占用。部分采样失败时同时返回已取得的读数与错误。 ([#350](https://github.com/AlonaBot/AlonaBot/pull/350))
- 插件可用 `sdk.DescribeMessage` 查询目标实例的消息格式与组合规则，用 `sdk.CheckMessage` 在发送前预检富消息；Adapter 作者可声明格式、扩展用途与组合规则，并实现可选的 `MessageChecker`。需要按原始片段处理部分发送结果时，可传入 `sdk.RequireOriginalSegmentIndexes()`；若 BeforeSend Hook 改写消息链，Core 会在平台发送前拒绝此次操作。 ([#351](https://github.com/AlonaBot/AlonaBot/pull/351))
- Adapter 上报的入站引用可携带原消息快照，插件事件与 PreEvent Hook 能读取原文、来源和时间。Core 校验快照归属并授权其中的媒体，出站发送时省略快照。 ([#351](https://github.com/AlonaBot/AlonaBot/pull/351))
- 组件配置支持按字段热更新，并可查询独立的配置修订和应用结果。组件作者在 `plugin_config_schema.json` 中为可热更新字段声明 `"reload":"hot"`，并登记 `OnConfigChanged`；默认策略为重启，混合修改也通过重启共同生效。管理客户端保存时携带读取到的配置修订，并用同一 `operation_id` 核对应用结果，避免重复应用。 ([#358](https://github.com/AlonaBot/AlonaBot/pull/358))
- 整合发行按 `internal/core/trust/preinstall.yaml` 收录 Agent、WebUI 与 Builtin，首次预装后默认启用；维护整合包时在此清单增减预装组件。QQ Adapter（`alonabot-adapter-qq`）登记为官方组件，安装时按官方来源识别。 ([#364](https://github.com/AlonaBot/AlonaBot/pull/364))
- 消息收发、编辑、撤回及平台事件提供单行摘要。`core_config.json` 新增 `log.message_content`，默认为 `true`；运维端可通过 `PUT /api/v1/logs/message-content` 提交 `{"message_content":false}` 立即关闭摘要中的文字内容，改为显示字数，媒体保留占位说明。 ([#365](https://github.com/AlonaBot/AlonaBot/pull/365))
- 插件可用 `sdk/tool.ConfirmRequired` 要求可信交互用户确认操作，即使管理员策略为 `allow`；`deny` 仍优先拒绝。 ([#351](https://github.com/AlonaBot/AlonaBot/pull/351))

### Changed

- **SDK 不兼容变更**：Bus 改名为 PubSub，插件将 `sdk/bus` import 改为 `sdk/pubsub`，同步包名引用；回调参数由 `*sdk.Context` 改为对应的 `*sdk.CommandContext`、`*sdk.EventContext`、`*sdk.RuleContext`、`*sdk.ServiceContext`、`*sdk.TaskContext`、`*sdk.SubscriptionContext` 或专用 Hook Context。等待消息移入 `Continue` 的 `*sdk.ContinuationContext` 回调并调用 `Wait`；任务和订阅改用 `SendTo` 等显式目标操作。完整映射见[迁移说明](https://github.com/AlonaBot/AlonaBot/blob/v0.7.0/docs/agent/development/upgrade-v0.6.md#回调与-context-类型)，使用新 SDK 重新构建前需完成迁移。 ([#354](https://github.com/AlonaBot/AlonaBot/pull/354))
- **归档元数据不兼容变更**：整合归档 `source.json` 的 `components` 改以组件 ID 为键。读取该文件的脚本需将 `agent`、`webui` 改为 `alonabot-agent-official`、`alonabot-webui-admin`，并按 ID 遍历清单以处理新增的 Builtin 等组件。 ([#364](https://github.com/AlonaBot/AlonaBot/pull/364))
- **日志格式变更**：消息与启动日志改为可独立阅读的摘要，控制台 INFO、DEBUG 隐去源码位置；事件处理命中日志降为 DEBUG。依赖旧正文、源码位置或 INFO 命中记录的采集与告警脚本需调整匹配规则，或改读日志文件和管理 API 的结构化字段；排查处理命中时启用 DEBUG。 ([#365](https://github.com/AlonaBot/AlonaBot/pull/365), [#368](https://github.com/AlonaBot/AlonaBot/pull/368))

### Removed

- **SDK 不兼容变更**：移除 `sdk/page` 内嵌页面套件及自动提供的 `kit.css`、`kit.js`、`qrcode.js`。扩展页作者需删除 `sdk/page` import、`page.Handler()` 挂载和 HTML 中这些公共资源的引用，只保留业务资源；使用负责装配公共样式与脚本的配套 WebUI，通过 `window.AlonaBot` 调用公共 API。 ([#359](https://github.com/AlonaBot/AlonaBot/pull/359))

### Fixed

- 旧 SDK 插件缺少 `sdk.config.prepare` 服务时，应用配置会保存待应用值并回退为重启，恢复旧插件的配置修改能力；Core 日志记录回退原因和配置应用失败原因。 ([#366](https://github.com/AlonaBot/AlonaBot/pull/366))
- 自动添加引用、提及、前缀或合并转发后，发送回执仍对应调用方原始片段下标，便于按部分成功结果补发。平台发送错误与回复关联保存错误同时发生时，调用方获得已有回执和两个错误原因。 ([#351](https://github.com/AlonaBot/AlonaBot/pull/351), [#355](https://github.com/AlonaBot/AlonaBot/pull/355))
- 普通入站消息及 PreEvent Hook 改写的消息在交付插件前校验结构，防止畸形实体范围进入插件。 ([#355](https://github.com/AlonaBot/AlonaBot/pull/355))
- 取消源码构建或停止 Core 时回收构建命令及其子进程；异步安装、更新任务失败时保留已影响的组件和 warning，便于运维核对部分完成的操作。 ([#355](https://github.com/AlonaBot/AlonaBot/pull/355))
- 私聊入站与出站摘要使用一致的会话名称；资源清理日志正文改用相对数据目录的路径，完整路径保留在结构化字段中。 ([#367](https://github.com/AlonaBot/AlonaBot/pull/367))

[0.5.0]: https://github.com/AlonaBot/AlonaBot/releases/tag/v0.5.0
