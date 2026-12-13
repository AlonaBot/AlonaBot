# AlonaBot 开发约定

本仓库维护 Core、SDK、协议、示例和整合发行。官方组件在各自仓库维护，入口见 [README](README.zh-CN.md#官方组件)；安装与使用文档在[文档站](https://github.com/AlonaBot/alonabot.github.io)。

## 项目背景

Core 是宿主进程；插件、Adapter、Agent、WebUI 都是独立进程，经 `internal/wire` 的 Protobuf 帧协议（TCP 或 stdio）与 Core 建立 Session 通信。官方组件在各自仓库，只依赖本仓的 `sdk/` 与 `contracts/`。跨模块 import 只允许[架构地图](docs/agent/architecture/dependencies.md#依赖方向)列出的边。

## 硬规则

以下摘自[编码规范](docs/agent/standards/README.md)，写代码时直接遵守，细节以原文为准；修改规范时同步本节。工具已检查的规则（gofmt、注释检查、golangci-lint）不在此列。

1. 校验只放在信任边界（协议输入、插件数据、用户配置、文件系统、外部响应）；包内与包间调用不重复判空，不为不可能的情况写兜底分支。
2. 限额、超时、重试、截断、降级要有契约或可复现故障依据；新依赖先说明必要性并取得维护者批准。
3. 错误用 `%w` 保留原因，只在有处理权的一层记录；部分成功与错误一起返回，不伪造空成功。
4. 日志、错误字符串、CLI 输出用英文，错误小写开头、不加句号；面向用户的文字走 i18n；代码注释在 `sdk/` 下用英文，其他目录用简体中文。
5. 日志正文写成能独立读懂的句子（组件、动作、结果、原因）。Core、SDK 和示例用普通 `slog` 写法，不传日志 ctx，不手填 `trace_id`。按[日志与程序输出](docs/agent/standards/logging-output.md)处理自定义级别，不为日志新增构造参数、结构字段或 context 值。
6. 文件、标识符和测试名按行为或职责命名，不用任务、工作包或决策编号。命名不用 `Kind`、`Info`、`Data`、`Item`、`Manager`、`Helper`、`Util`、`Common` 等泛词，字段与导出符号不缩写（`Cfg`、`Mgr`、`Msg`、`Req`）；包名不用 `util`、`common`、`types`。
7. 有含义的数值和字符串写成命名常量，同一个值只定义一次。
8. 导出声明及所有具名函数、方法（含私有函数和方法）写文档注释，以标识符开头；函数直接说明职责及实际契约，按需写明直接修改的字段、nil 和失败语义，不写「X 是……」或实现流程，任何声明都不以「用于」开头；有意义的同层级阶段用 `// 1. ...` step 注释，写目的与必要顺序；不同逻辑块之间空一行；注释只写现状，不写计划或进度；`sdk/` 的导出函数和方法另写简短用法代码、参数与错误、文档站链接。详见[包文档与注释](docs/agent/standards/comments.md)。
9. 修改内部签名或语义时同步全部调用方；已发布的状态库迁移和公开接口按[版本与兼容性](docs/agent/standards/compatibility.md#版本与兼容性)维护。
10. 只为核心契约新增提交的测试：协议兼容（字段号、帧格式）、状态库迁移与持久化恢复、权限与安全边界、跨进程会话生命周期（崩溃、取消、重连、休眠唤醒）；放在负责的包里，PR 写明守住的契约，每个 PR 默认最多一个。功能行为与其余测试写在 `*_local_test.go`，不提交；不新增 `sdk/` 的 `Example`。
11. Core 状态库（`internal/core/state`）经 GORM 读写，不写 SQL 文本或 `Where("col = ?")` 字符串条件。DDL 和迁移表结构见[状态库规范](docs/agent/standards/state-store.md)，SQL 文件遵循[分目录规则](docs/agent/standards/code-structure.md#sql-文件)。
12. 追踪、调用关联等附加功能放在调用必经的入口，不插进业务函数，也不为它增加参数、返回值或局部变量。见[业务函数只做业务](docs/agent/standards/code-structure.md#业务函数只做业务)。

## 先读什么

维护技能位于 `.agents/skills/`，客户端未自动发现时直接读取下表链接；只加载本次任务需要的入口。各分类及其页面见[中文维护文档](docs/agent/README.md)。

| 任务 | 先读 | 完成前检查 |
| --- | --- | --- |
| 第一次了解项目或整体设计 | [设计导读](docs/agent/concepts/README.md)、[架构地图](docs/agent/architecture/README.md) | 能说清改动落在哪个组件、哪段协议或哪类状态 |
| 实现、诊断、重构或设计 Go 代码 | [开发技能](.agents/skills/alonabot-develop/SKILL.md)、[架构地图](docs/agent/architecture/README.md)、[编码规范](docs/agent/standards/README.md) | 所有者、调用者、允许的依赖边与必要相邻修改完整；`golangci-lint run` 无新增问题 |
| 新增或修改代码注释 | [注释技能](.agents/skills/alonabot-code-commenting/SKILL.md) | 包文档、文档注释、字段与 step 注释符合现状 |
| 命名或在注释、文档中使用领域词 | [术语表](docs/agent/concepts/glossary.md) | 用表中叫法；新概念已补进术语表 |
| 选择测试、复现失败或记录验证 | [测试技能](.agents/skills/alonabot-test/SKILL.md)、[源码开发](docs/agent/development/verification.md#验证改动) | 新增的提交测试属于核心契约类别；其余写在 `*_local_test.go` |
| 审查分支、commit 或 PR | [审查技能](.agents/skills/alonabot-review/SKILL.md) | 行为与规范两轴，问题有位置、影响和修复方案 |
| 准备或更新 PR、诊断 GitHub Actions | [PR 技能](.agents/skills/alonabot-pr/SKILL.md)、[贡献流程](CONTRIBUTING.zh-CN.md) | 授权、模板、当前 head 的检查及真实未运行项 |
| 修改文档、AGENTS/CLAUDE 或仓库技能 | [文档技能](.agents/skills/alonabot-docs/SKILL.md) | 中文维护文档权威单一、链接有效 |
| 修复或审查已经发生的典型问题 | [开发教训](docs/agent/lessons/README.md) | 符合收录标准时随修复更新条目，并链接到证据和规范 |
| 新增包或跨包 import | [依赖方向](docs/agent/architecture/dependencies.md) | 依赖表允许这条边，或同步修改依赖表 |
| 编写官方插件、Adapter、Agent 或示例 | [组件开发文档](https://alonabot.github.io/docs/tutorial/project)、[Agent API](docs/agent/reference/agent/README.md) | 依赖、存储与常驻内存符合指南 |
| 构建、依赖、生成代码 | [源码开发](docs/agent/development/README.md) | 按需运行 `go generate ./...`、`go test`、`go build ./...` |
| 打包与发布 | [发行维护](docs/agent/releasing.md) | 发布授权与版本记录 |

## 工作约定

- 沟通、仓库维护文档、技能和 commit message 使用简体中文；`sdk/` 的注释使用英文，其他注释使用简体中文；根 README 保留中英两份，用户使用与组件开发指南由文档站维护；标识符、日志、错误与 CLI 输出使用英文。用户界面通过 i18n 提供。
- commit message 遵循 Conventional Commits，格式为 `type(scope): 中文摘要`；破坏性变更用 `type(scope)!: 中文摘要`，并在 footer 中以 `BREAKING CHANGE: ` 简述影响。具体规则见[贡献指南](CONTRIBUTING.zh-CN.md)。
- 先读取受影响实现、调用方和当前 diff；保留用户已有改动，Git 写操作使用独立 worktree。提交、推送、合并和发布按本次明确授权执行。
- 新依赖先说明必要性与替代方案，取得维护者明确批准。生成代码修改源文件后重新生成，不手改生成产物。
- 只在外部输入与信任边界进行必要校验；错误保留原始原因，业务副作用的重试与超时遵循现行行为，可调参数登记在 `internal/tune`。
- 内部签名或语义变化时同步全部调用方；已发布接口与状态库按[版本与兼容性](docs/agent/standards/compatibility.md#版本与兼容性)维护。
- 验证与改动规模匹配。文档和模板检查内容、链接及空白；代码运行受影响检查，跨模块变更独立审查。不把 fixture、模拟服务或交叉编译结果记成真实平台的验证。
- ADR、spec、goal、计划及历史验收资料在本机维护区维护，CI 拒绝它们进入 main；凭据、运行数据和临时文件留在本机。
