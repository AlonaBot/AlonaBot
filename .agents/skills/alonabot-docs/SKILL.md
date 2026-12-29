---
name: alonabot-docs
description: 修改 AlonaBot 文档、AGENTS/CLAUDE 或仓库技能时使用；维护单一权威、准确状态和干净检出可读取的相对引用，不扩展为产品实现。
---

# 维护 AlonaBot 文档与技能

本技能负责文档归属、代理路由和说明准确性。先读受影响的实现、协议或工作流，再修改其现有权威文档。

## 选择唯一所有者

- 协议字段与消息结构：[Protobuf 定义](../../../contracts/proto/alonabot/v1)；文档只解释，不另立契约，不复述字段号。
- 协议行为语义（帧格式、握手顺序、调用、服务与能力协商）：[`docs/reference/protocol/`](../../../docs/reference/protocol)；改 `.proto` 的纪律：[协议演进规则](../../../docs/standards/protocol-evolution.md)。
- 整体设计与设计理由：[`docs/concepts/`](../../../docs/concepts)，只写原因与一句概括，细节链接参考页。
- 模块边界与依赖方向：[模块与职责](../../../docs/architecture/modules.md)、[依赖方向](../../../docs/architecture/dependencies.md)；状态归属：[状态归属](../../../docs/architecture/state-ownership.md)；跨模块的运行时流程：[`docs/architecture/runtime/`](../../../docs/architecture/runtime/README.md) 下对应主题页；追踪、诊断与遥测：[可观测性](../../../docs/architecture/observability.md)。
- 编码规范：`docs/standards/` 下按主题一页，例如注释写法 [comments.md](../../../docs/standards/comments.md)、测试提交 [tests.md](../../../docs/standards/tests.md)、限额与可调参数 [code-structure.md](../../../docs/standards/code-structure.md#限额与故障处理)、程序输出与日志 [logging-output.md](../../../docs/standards/logging-output.md)。
- 领域词：[CONTEXT.md](../../../CONTEXT.md)，每个词一两句定义，格式为 `**词**：定义`，停用的叫法写在 `_Avoid_：` 后；行为细节写在规范页或参考页。只定义 Core、SDK、协议与管理接口的词，组件内部的词由各组件仓库定义，同一个词不在两个仓库重复。
- 验证范围选择：[验证改动](../../../docs/development/verification.md)；CI 触发范围：[GitHub Actions](../../../docs/development/github-actions.md)（以 `.github/workflows/ci.yml` 为准）；生成、环境与依赖审批：`docs/development/` 下对应页面；版本迁移：[`docs/upgrading/`](../../../docs/upgrading/README.md)。
- 管理 API 与运行管理：[`docs/reference/management/`](../../../docs/reference/management)；管理认证与登录：[管理认证](../../../docs/reference/management/access/authentication.md)；调优参数缺省值：[`internal/shared/tune/params.go`](../../../internal/shared/tune/params.go)，文档写参数名并链接[调优参数](../../../docs/reference/management/access/tuning.md)。
- 组件作者的 SDK 用法：[组件开发文档](https://alonabot.github.io/docs/tutorial/project)与 `sdk/` 下各声明的 go doc 注释，本仓库不另写 SDK 用法页；Core 侧的消息与 Agent 契约：[`docs/reference/message/`](../../../docs/reference/message)、[`docs/reference/agent/`](../../../docs/reference/agent)。
- 打包与发布：[发行维护](../../../docs/development/releasing.md)。
- 审查时先看什么、哪些意见不用提：[REVIEW.md](../../../REVIEW.md)，编码规则仍写在规范页。
- 贡献流程：[CONTRIBUTING](../../../CONTRIBUTING.zh-CN.md)；版本变化：[changelog](../../../changelog/README.zh-CN.md)。
- 代理入口：根 [AGENTS.md](../../../AGENTS.md) 只放路由与必要红线，`CLAUDE.md` 保留薄引用；重复的项目流程写成 `.agents/skills/alonabot-*/SKILL.md`。
- 安装、使用和日常运维由文档站 [AlonaBot/alonabot.github.io](https://github.com/AlonaBot/alonabot.github.io) 维护，本仓库只链接。写之前先查文档站：教人写组件、填设置或用命令行操作的内容放那边，参考页只写接口契约与 Core 的行为。
- ADR、spec、goal 与计划等个人维护资料在本机维护区维护，CI 拒绝它们进入 main；main 的公共文档保持自包含。

## 保持说明可用

仓库维护文档、commit message 和仓库技能用简体中文；代码注释的语言见[注释技能](../alonabot-code-commenting/SKILL.md)。仓库维护内容以 [`docs/`](../../../docs/README.md) 下的中文文档为唯一权威；根 `README.md` 与 `README.zh-CN.md` 保留并同步，安装、使用与组件开发指南由文档站提供中英内容。

文档按 wiki 方式组织：一页只讲一个主题。每个目录的 `README.md` 只描述本目录的直接子项（子页面或子目录），不描述上级目录的内容，也不替上级目录承担对外指引；`docs/README.md` 列出 `docs/` 的各分类，按读者要做的事划分。新增、改名或删除页面时，同步所属目录的 `README.md` 及所有受影响的相对链接。代理路由（AGENTS.md 与技能）直接链接任务需要的具体页面和锚点，目录 `README.md` 至多作为一处总索引。

标识符、命令和报错保留原文。技能的 `name` 与目录一致，`description` 写明触发条件；`agents/openai.yaml` 的提示引用 `$技能名`，不依赖维护者机器路径、全局技能或个人代理配置。

普通文档标题后的导语说明负责范围与更新时机。新增规则前先找现有所有者，不在多处重复。

状态来自当前分支与实际证据：不把未合并的实现写成 main 已有，不把写好的 workflow 写成已经执行的检查。公开声明保留事实、版本、平台与单位，不为文案整齐弱化行为或丢掉已知失败。

## 排版

- 表格只用来列举格式一致的条目，每格一两句短话。需要解释的内容放到表格下方或单独一节，不把多条关系、长段说明塞进同一格。
- 一份文档只负责一类事情，发现一页描述多个主题时拆成多页，并同步所属目录的 `README.md` 与受影响的链接。
- 一节只讲一件事。一段超过 200 字左右时，拆成小标题或列表。
- 一份文档列举多个对象（表、包、接口、命令）时，每个对象占一行，写名称、一句用途和指向定义的链接，参照[数据库表结构](../../../docs/architecture/database-schema.md)。字段、参数等细节写在定义处的注释里，文档不重复。
- 参考文档只写现状，不写「原来是 X，现在改成 Y」这类迁移说明；版本变化写进 [changelog](../../../changelog/README.zh-CN.md)。

## 完成检查

运行 `git diff --check` 和 `go run ./scripts/doccheck`（检查链接、锚点、写出的文件路径和数据表清单，新文件要先 `git add`），核对技能 frontmatter 与 YAML，确认改动落在中文权威文档，涉及根 README 时检查中英两份。缺少校验工具时先报告，不自动安装依赖。文档任务不启动产品实现、发布或整库重构。
