# AlonaBot 中文维护文档

这里维护 Core、SDK 与协议的设计、架构、开发规范、教训、接口参考和发行流程。安装、使用与组件开发指南见[文档入口](../index.md)。

- [AlonaBot 设计导读](concepts/README.md)
  - [进程模型](concepts/process-model.md)：组件进程、两种传输、休眠与同进程模式
  - [协议与 Session](concepts/protocol-session.md)：协议定义、握手与 Session
  - [事件、消息与路由](concepts/events-routing.md)：身份、分发顺序、匹配与菜单、服务调用和发布订阅
  - [状态、代次与更新](concepts/state-generations.md)：状态归属、代次与候选更新流程
  - [信任边界](concepts/trust-boundary.md)：插件、插件页面、平台用户与管理入口的信任边界
  - [AlonaBot 术语表](concepts/glossary.md)：项目领域词的唯一出处

- [AlonaBot 架构地图](architecture/README.md)
  - [模块与职责](architecture/modules.md)：各模块的路径、职责与不负责的内容
  - [依赖方向与检查](architecture/dependencies.md)：模块间允许的 import 边、文件组织与依赖检查
  - [状态归属](architecture/state-ownership.md)：各类持久状态的位置与所有者
  - [数据库表结构](architecture/database-schema.md)：SQLite 数据表总览、字段作用与键约束
  - [运行中的配置发布](architecture/config-publish.md)：运行中配置发布的所有者与流程

- [源码开发](development/README.md)
  - [准备环境与 CLI 版本](development/environment.md)：工具链准备与 CLI 版本查询
  - [依赖管理](development/dependencies.md)：锁定版本与直接依赖的允许用途
  - [官方组件开发](development/official-components.md)：官方组件仓库的开发与测试
  - [代码生成](development/codegen.md)：Protobuf、生成器与 changelog 的重新生成
  - [验证改动](development/verification.md)：提交前钩子与按改动选择的检查
  - [GitHub Actions](development/github-actions.md)：CI 工作流与各项检查
  - [开发运行与热部署](development/dev-run.md)：构建、开发运行与热部署
  - [渲染图片](development/rendering.md)：SDK 渲染、素材和错误
  - [按回调选择 Context](development/contexts.md)：各回调的 Context 类型与可用操作
  - [协议与会话行为](development/protocol-behavior.md)：协议版本、帧、会话与调用行为
  - [运行中的配置变更](development/config-changes.md)：热重载配置与 OnConfigChanged

- [AlonaBot 编码规范](standards/README.md)
  - [命名与常量](standards/naming.md)：领域术语、命名规则与命名常量
  - [代码组织与边界检查](standards/code-structure.md)：按职责分文件，只在信任边界校验
  - [日志与程序输出](standards/logging-output.md)：slog 默认 Logger 与英文程序输出
  - [版本与兼容性](standards/compatibility.md)：状态库迁移与公开接口的版本规则
  - [Core 状态库不写 SQL](standards/state-store.md)：Core 状态库经 GORM 读写，DDL 用 go:embed 读入
  - [包文档与注释](standards/comments.md)：包文档、文档注释、step 注释与空行
  - [测试提交规则](standards/tests.md)：只提交集成测试、协议编号检查与 SDK 的 `Example`

- [开发教训](lessons/README.md)
  - [组件激活检查依赖日志正文](lessons/activation-log-matching.md)：端到端测试仍等旧启动日志，发行检查超时
  - [旧组件缺少配置热更新服务](lessons/configuration-service-compatibility.md)：应用配置时向旧 SDK 调用了尚未登记的服务
  - [事务回滚丢失取消原因](lessons/transaction-cancellation.md)：事务结束错误掩盖正常退出
  - [为测试在生产代码里加判空](lessons/test-only-nil-checks.md)：代理为测试检查正式装配始终提供的凭证登记表
  - [SDK 重构时擅自改了命令 API](lessons/sdk-public-api-changes.md)：未经同意更换命令参数写法并新增方法，合并前撤回

- [参考](reference/README.md)
  - [Core 管理 API 与运行机制](reference/management/README.md)
    - [Core 设置与 HTTP 入口](reference/management/settings.md)：Core 设置文件、HTTP 入口与日志设置
    - [组件配置更新](reference/management/config-updates.md)：组件配置的保存、应用与修订
    - [管理 API](reference/management/api.md)：管理 API 的认证、端点与错误
    - [组件安装](reference/management/install.md)：组件安装、更新、来源与启停
    - [组件下载镜像](reference/management/mirrors.md)：GitHub API 基址与归档下载镜像
    - [插件休眠](reference/management/hibernation.md)：插件休眠的准入、回调与唤醒
    - [日志摘要与详情](reference/management/logs.md)：日志正文、摘要与详情

  - [Agent、服务与生命周期 API](reference/agent/README.md)
    - [可用状态](reference/agent/status.md)：各项 Agent 接口的实现状态
    - [Generate 与 Run](reference/agent/generate-run.md)：llm.Generate 与 agent.Run 的请求与模式
    - [AI 钩子、提示词与响应修改](reference/agent/hooks.md)：AI 钩子、提示词注入与响应修改
    - [Core 通用接口与传输规范](reference/agent/service-protocol.md)：服务发现、流式调用等 Core 通用接口
    - [Goal 管理与恢复](reference/agent/goals.md)：Goal 的创建、管理与恢复
    - [SDK 路径、Schema 与协议目标](reference/agent/sdk-paths.md)：SDK 包路径、Schema 与服务目标格式
    - [注入、跨块改写和手动恢复示例](reference/agent/hook-examples.md)：注入、跨块改写与手动恢复示例
    - [读取入站引用](reference/agent/inbound-references.md)：读取入站消息引用的原消息
    - [按目标查询与预检出站消息](reference/agent/outbound-messages.md)：按目标查询与预检出站消息
    - [SDK 具名取值](reference/agent/named-values.md)：SDK 固定取值字段的具名枚举

- [发行维护](releasing.md)：准备发行说明、构建和验收归档与镜像
