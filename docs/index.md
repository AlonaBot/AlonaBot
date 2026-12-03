# AlonaBot documentation / 文档

[Wiki](https://github.com/AlonaBot/AlonaBot/wiki) · [Discussions / 讨论区](https://github.com/AlonaBot/AlonaBot/discussions) · [Security reports / 安全报告](../SECURITY.md)

| Task / 任务 | English | 简体中文 |
| --- | --- | --- |
| Install, use and operate a bot / 安装、使用与运维 | [User documentation](https://alonabot.github.io/en/docs/usage/install) | [用户文档](https://alonabot.github.io/docs/usage/install) |
| Understand the design / 了解整体设计 | [Design guide](en/concepts/README.md) | [设计导读](zh-CN/concepts/README.md) |
| Look up domain terms / 查领域术语 | [Glossary](en/concepts/glossary.md) | [术语表](zh-CN/concepts/glossary.md) |
| Management API and runtime behavior / 管理 API 与运行机制 | [Management reference](en/reference/management/README.md) | [管理参考](zh-CN/reference/management/README.md) |
| Develop components / 开发组件 | [Plugin guide](https://alonabot.github.io/en/docs/tutorial/project) | [插件开发指南](https://alonabot.github.io/docs/tutorial/project) |
| Build, reload and test / 构建、热重载与测试 | [Development](en/development/README.md) | [源码开发](zh-CN/development/README.md) |
| Run and debug devbot / 运行与调试 devbot | [Tutorial](../examples/devbot/README.md) | [教程](../examples/devbot/README.zh-CN.md) |
| Contribute and follow coding rules / 贡献流程与编码规则 | [Contributing](../CONTRIBUTING.md) | [贡献指南](../CONTRIBUTING.zh-CN.md) |
| Release contents, upgrades and limitations / 发行内容、升级与限制 | [Changelog](../changelog/README.md) | [更新日志](../changelog/README.zh-CN.md) |

[Runnable examples / 可运行示例](../examples/plugins): echo、lifecycle、showcase、configdb、media。

维护者入口：[架构地图](zh-CN/architecture/README.md)、[发行维护](releasing.md)。

## Catalog / 页面目录

Every page, grouped by directory. Each directory's README lists the same pages. / 全部页面按目录列出，各目录的 README 列出同样的页面。

### 简体中文

- [AlonaBot 设计导读](zh-CN/concepts/README.md)
  - [进程模型](zh-CN/concepts/process-model.md)：组件进程、两种传输、休眠与同进程模式
  - [协议与 Session](zh-CN/concepts/protocol-session.md)：协议定义、握手与 Session
  - [事件、消息与路由](zh-CN/concepts/events-routing.md)：身份来源、事件与消息、路由、服务调用和发布订阅
  - [状态、代次与更新](zh-CN/concepts/state-generations.md)：状态归属、代次与候选更新流程
  - [信任边界](zh-CN/concepts/trust-boundary.md)：插件、插件页面、平台用户与管理入口的信任边界
  - [AlonaBot 术语表](zh-CN/concepts/glossary.md)：项目领域词的唯一出处

- [AlonaBot 架构地图](zh-CN/architecture/README.md)
  - [模块与职责](zh-CN/architecture/modules.md)：各模块的路径、职责与不负责的内容
  - [依赖方向与检查](zh-CN/architecture/dependencies.md)：模块间允许的 import 边、文件组织与依赖检查
  - [状态归属](zh-CN/architecture/state-ownership.md)：各类持久状态的位置与所有者
  - [运行中的配置发布](zh-CN/architecture/config-publish.md)：运行中配置发布的所有者与流程

- [源码开发](zh-CN/development/README.md)
  - [准备环境与 CLI 版本](zh-CN/development/environment.md)：工具链准备与 CLI 版本查询
  - [依赖管理](zh-CN/development/dependencies.md)：锁定版本与直接依赖的允许用途
  - [官方组件开发](zh-CN/development/official-components.md)：官方组件仓库的开发与测试
  - [代码生成](zh-CN/development/codegen.md)：Protobuf、生成器与 changelog 的重新生成
  - [验证改动](zh-CN/development/verification.md)：提交前钩子与按改动选择的检查
  - [GitHub Actions](zh-CN/development/github-actions.md)：CI 工作流与各项检查
  - [开发运行与热部署](zh-CN/development/dev-run.md)：构建、开发运行与热部署
  - [按回调选择 Context](zh-CN/development/contexts.md)：各回调的 Context 类型与可用操作
  - [协议与会话行为](zh-CN/development/protocol-behavior.md)：协议版本、帧、会话与调用行为
  - [运行中的配置变更](zh-CN/development/config-changes.md)：热重载配置与 OnConfigChanged

- [AlonaBot 编码规范](zh-CN/standards/README.md)
  - [命名与常量](zh-CN/standards/naming.md)：领域术语、命名规则与命名常量
  - [代码组织与边界检查](zh-CN/standards/code-structure.md)：按职责分文件，只在信任边界校验
  - [日志与程序输出](zh-CN/standards/logging-output.md)：slog 默认 Logger 与英文程序输出
  - [版本与兼容性](zh-CN/standards/compatibility.md)：状态库迁移与公开接口的版本规则
  - [Core 状态库不写 SQL](zh-CN/standards/state-store.md)：Core 状态库经 GORM 读写，DDL 用 go:embed 读入
  - [包文档与注释](zh-CN/standards/comments.md)：包文档、文档注释、step 注释与空行
  - [测试提交规则](zh-CN/standards/tests.md)：只提交集成测试与协议编号检查

- [Core 管理 API 与运行机制](zh-CN/reference/management/README.md)
  - [Core 设置与 HTTP 入口](zh-CN/reference/management/settings.md)：Core 设置文件、HTTP 入口与日志设置
  - [组件配置更新](zh-CN/reference/management/config-updates.md)：组件配置的保存、应用与修订
  - [管理 API](zh-CN/reference/management/api.md)：管理 API 的认证、端点与错误
  - [组件安装](zh-CN/reference/management/install.md)：组件安装、更新、来源与启停
  - [组件下载镜像](zh-CN/reference/management/mirrors.md)：GitHub API 基址与归档下载镜像
  - [插件休眠](zh-CN/reference/management/hibernation.md)：插件休眠的条件、策略与唤醒
  - [日志摘要与详情](zh-CN/reference/management/logs.md)：日志正文、摘要与详情

- [Agent、服务与生命周期 API](zh-CN/reference/agent/README.md)
  - [可用状态](zh-CN/reference/agent/status.md)：各项 Agent 接口的实现状态
  - [Generate 与 Run](zh-CN/reference/agent/generate-run.md)：llm.Generate 与 agent.Run 的请求与模式
  - [AI 钩子、提示词与响应修改](zh-CN/reference/agent/hooks.md)：AI 钩子、提示词注入与响应修改
  - [Core 通用接口与传输规范](zh-CN/reference/agent/service-protocol.md)：服务发现、流式调用等 Core 通用接口
  - [Goal 管理与恢复](zh-CN/reference/agent/goals.md)：Goal 的创建、管理与恢复
  - [SDK 路径、Schema 与协议目标](zh-CN/reference/agent/sdk-paths.md)：SDK 包路径、Schema 与服务目标格式
  - [注入、跨块改写和手动恢复示例](zh-CN/reference/agent/hook-examples.md)：注入、跨块改写与手动恢复示例
  - [读取入站引用](zh-CN/reference/agent/inbound-references.md)：读取入站消息引用的原消息
  - [按目标查询与预检出站消息](zh-CN/reference/agent/outbound-messages.md)：按目标查询与预检出站消息
  - [SDK 具名取值](zh-CN/reference/agent/named-values.md)：SDK 固定取值字段的具名枚举

### English

- [AlonaBot design guide](en/concepts/README.md)
  - [Process model](en/concepts/process-model.md): Component processes, transports, hibernation and in-process mode
  - [Protocol and Sessions](en/concepts/protocol-session.md): Protocol definitions, handshake and Sessions
  - [Events, messages and routing](en/concepts/events-routing.md): Identity, events and messages, routing, service calls and pub/sub
  - [State, generations and updates](en/concepts/state-generations.md): State ownership, generations and the candidate update flow
  - [Trust boundaries](en/concepts/trust-boundary.md): Trust boundaries for plugins, plugin pages, platform users and management access
  - [AlonaBot glossary](en/concepts/glossary.md): Single source for project domain terms

- [Source development](en/development/README.md)
  - [Environment and CLI version](en/development/environment.md): Toolchain setup and CLI version queries
  - [Dependency management](en/development/dependencies.md): Locked versions and approved uses of direct dependencies
  - [Official component development](en/development/official-components.md): Developing and testing official component repositories
  - [Code generation](en/development/codegen.md): Regenerating Protobuf, generator and changelog outputs
  - [Verify changes](en/development/verification.md): Pre-commit hook and checks for each kind of change
  - [GitHub Actions](en/development/github-actions.md): CI workflows and their checks
  - [Development runs and hot reload](en/development/dev-run.md): Building, development runs and hot reload
  - [Choose Context by callback](en/development/contexts.md): Context types and operations available in each callback
  - [Protocol and session behavior](en/development/protocol-behavior.md): Protocol version, frames, session and call behavior
  - [Configuration changes while running](en/development/config-changes.md): Hot-reload configuration and OnConfigChanged

- [AlonaBot coding standards](en/standards/README.md)
  - [Names and constants](en/standards/naming.md): Domain terms, naming rules and named constants
  - [Code organization and boundary checks](en/standards/code-structure.md): Files by responsibility; validate only at trust boundaries
  - [Logging and program output](en/standards/logging-output.md): Default slog logger and English program output
  - [Versioning and compatibility](en/standards/compatibility.md): Versioning rules for state migrations and public APIs
  - [Core state uses GORM](en/standards/state-store.md): Core state access through GORM; DDL through go:embed
  - [Package docs and comments](en/standards/comments.md): Package docs, doc comments, step comments and spacing
  - [Test submission rules](en/standards/tests.md): Commit only integration tests and protocol number checks

- [Core management API and runtime behavior](en/reference/management/README.md)
  - [Core settings and HTTP entry point](en/reference/management/settings.md): Core settings file, HTTP entry point and logging settings
  - [Component configuration updates](en/reference/management/config-updates.md): Saving, applying and revising component configuration
  - [Management API](en/reference/management/api.md): Management API authentication, endpoints and errors
  - [Component installation](en/reference/management/install.md): Component installation, updates, sources and start/stop
  - [Component download mirrors](en/reference/management/mirrors.md): GitHub API base and archive download mirrors
  - [Plugin hibernation](en/reference/management/hibernation.md): Plugin hibernation conditions, policy and wake-up
  - [Log summaries and details](en/reference/management/logs.md): Log text, summaries and details

- [Agent, service and lifecycle API](en/reference/agent/README.md)
  - [Matcher builders and sleep](en/reference/agent/matchers.md): Matcher builders, dispatch order and OnSleep
  - [Generate and Run](en/reference/agent/generate-run.md): llm.Generate and agent.Run requests and modes
  - [Eight Agent hook stages](en/reference/agent/hooks.md): The eight Agent hook stages
  - [Generic service protocol](en/reference/agent/service-protocol.md): Service discovery, streaming and other generic Core interfaces
  - [Persistent Goal management](en/reference/agent/goals.md): Persistent Goal management
  - [Read inbound references](en/reference/agent/inbound-references.md): Reading the original message behind an inbound reference
  - [Query and check outbound messages by target](en/reference/agent/outbound-messages.md): Querying and checking outbound messages by target
  - [Named SDK values](en/reference/agent/named-values.md): Named enums for fixed-value SDK fields
