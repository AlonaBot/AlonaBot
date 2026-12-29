# AlonaBot 开发约定

本仓库维护 Core、SDK、协议、示例和整合发行。官方组件在各自仓库维护，入口见 [README](README.zh-CN.md#官方组件)；安装与使用文档在[文档站](https://github.com/AlonaBot/alonabot.github.io)。

## 项目背景

Core 是宿主进程；插件、Adapter、Agent、WebUI 都是独立进程，经 `internal/shared/wire` 的 Protobuf 帧协议（TCP 或 stdio）与 Core 建立 Session 通信。官方组件只依赖本仓的 `sdk/` 与 `contracts/`；跨模块 import 只允许[依赖方向](docs/agent/architecture/dependencies.md#依赖方向)列出的边。

## 硬规则

写代码时直接遵守，细节以各条链接的规范页为准；修改规范时同步本节。工具已检查的规则（gofmt、注释检查、golangci-lint）不在此列。

1. 校验只放在信任边界（协议输入、插件数据、用户配置、文件系统、外部响应），包内与包间调用不重复判空、不为不可能的情况写兜底分支，见[边界校验](docs/agent/standards/code-structure.md#只在边界做检查不做防御性编程)。
2. 限额、超时、重试、截断、降级要有契约要求或可复现故障依据，可调参数登记在 `internal/shared/tune`，新依赖先说明必要性与替代方案并取得维护者批准，见[限额与故障处理](docs/agent/standards/code-structure.md#限额与故障处理)与[依赖管理](docs/agent/development/dependency-approval.md)。
3. 错误用 `%w` 保留原因、只在有处理权的一层记录，部分成功与错误一起返回、不伪造空成功，见[错误与部分成功](docs/agent/standards/code-structure.md#错误与部分成功)。
4. 日志、错误字符串、CLI 输出用英文（错误小写开头、不加句号），面向用户的文字走 i18n，代码注释在 `sdk/` 下用英文、其他目录用简体中文，见[程序输出用英文](docs/agent/standards/logging-output.md#程序输出用英文)。
5. 日志正文写成能独立读懂的句子，用普通 `slog` 写法记录，不传日志 ctx、不手填 `trace_id`、不为日志新增构造参数、结构字段或 context 值，见[日志与程序输出](docs/agent/standards/logging-output.md)。
6. 文件、标识符和测试名按行为或职责命名，不用任务编号、`Kind`/`Info`/`Data`/`Manager`/`Util` 等泛词或 `Cfg`/`Mgr`/`Msg`/`Req` 等缩写，包名不用 `util`、`common`、`types`，见[命名与常量](docs/agent/standards/naming.md#命名)。
7. 有含义的数值和字符串写成命名常量，同一个值只定义一次，见[不写魔法值](docs/agent/standards/naming.md#不写魔法值)。
8. 每个包和导出声明都写文档注释。私有函数和方法须写明名称与签名未表达的契约。声明注释以标识符开头，多阶段流程用编号 step 注释，只写现状。`sdk/` 中供开发者直接调用的入口附用法代码，getter 和一句话已说清的函数省略用法代码。文档站有对应章节时，导出函数和方法须附该章节的英文链接。详见[SDK 注释](docs/agent/standards/comments.md#sdk-注释)。
9. 修改内部签名或语义时同步全部调用方，已发布的状态库迁移和公开接口按[版本与兼容性](docs/agent/standards/compatibility.md#版本与兼容性)维护。
10. 只为核心契约（协议兼容、状态库迁移与持久化恢复、权限与安全边界、跨进程会话生命周期）新增提交的测试，其余写在被忽略的 `*_local_test.go`，见[测试提交规则](docs/agent/standards/tests.md#测试提交规则)。
11. Core 状态库（`internal/core/state`）经 GORM 读写，不写 SQL 文本或 `Where("col = ?")` 字符串条件，DDL 按[分目录规则](docs/agent/standards/code-structure.md#sql-文件)放在 SQL 文件，见[状态库规范](docs/agent/standards/state-store.md)。
12. 追踪、调用关联等附加功能放在调用必经的入口，不插进业务函数，也不为它增加参数、返回值或局部变量，见[业务函数只做业务](docs/agent/standards/code-structure.md#业务函数只做业务)。

## 先读什么

维护技能位于 `.agents/skills/`，客户端未自动发现时直接读取下表链接；只加载本次任务需要的入口。表外的维护页面见[维护文档索引](docs/agent/README.md)。

| 任务 | 先读 | 完成前检查 |
| --- | --- | --- |
| 第一次了解项目或整体设计 | [组件角色](docs/agent/concepts/README.md#组件与角色)、[进程模型](docs/agent/concepts/process-model.md)、[模块与职责](docs/agent/architecture/modules.md) | 能说清改动落在哪个组件、哪段协议或哪类状态 |
| 实现、诊断、重构或设计 Go 代码 | [开发技能](.agents/skills/alonabot-develop/SKILL.md)、[模块与职责](docs/agent/architecture/modules.md)、[依赖方向](docs/agent/architecture/dependencies.md#依赖方向)、[Go 风格](docs/agent/standards/README.md#风格基线)、[代码组织](docs/agent/standards/code-structure.md)、[资源释放](docs/agent/standards/code-structure.md#取消与资源释放) | 所有者、调用者、允许的依赖边与必要相邻修改完整；`golangci-lint run` 无新增问题 |
| 新增包或跨包 import | [依赖方向](docs/agent/architecture/dependencies.md#依赖方向) | 依赖表允许这条边，或同步修改依赖表 |
| 修改协议或 `.proto` | [协议演进规则](docs/agent/standards/protocol-evolution.md)、[分帧与 Session](docs/reference/protocol/session.md)、[协议版本](docs/reference/protocol/versioning.md) | 字段号与枚举值保留，生成产物已更新 |
| 修改状态库或迁移 | [状态库规范](docs/agent/standards/state-store.md)、[状态归属](docs/agent/architecture/state-ownership.md)、[状态库迁移](docs/agent/standards/compatibility.md#core-状态库迁移) | 升级保留数据，全新建库结构正确 |
| 新增或修改代码注释 | [注释技能](.agents/skills/alonabot-code-commenting/SKILL.md)、[包文档与注释](docs/agent/standards/comments.md) | 包文档、文档注释、字段与 step 注释符合现状 |
| 命名或在注释、文档中使用领域词 | [术语表](docs/agent/concepts/glossary.md)、[命名与常量](docs/agent/standards/naming.md) | 用表中叫法；新概念已补进术语表 |
| 选择测试、复现失败或记录验证 | [测试技能](.agents/skills/alonabot-test/SKILL.md)、[测试提交规则](docs/agent/standards/tests.md)、[按影响范围选择测试](docs/agent/development/verification.md#按影响范围选择测试) | 新增的提交测试属于核心契约类别；其余写在 `*_local_test.go` |
| 审查分支、commit 或 PR | [审查重点](REVIEW.md)、[审查技能](.agents/skills/alonabot-review/SKILL.md) | 行为与规范两轴，问题有位置、影响和修复方案 |
| 准备或更新 PR、诊断 GitHub Actions | [PR 技能](.agents/skills/alonabot-pr/SKILL.md)、[提交 PR](CONTRIBUTING.zh-CN.md#提交-pr)、[GitHub Actions](docs/agent/development/github-actions.md) | 授权、模板、当前 head 的检查及真实未运行项 |
| 修改文档、AGENTS/CLAUDE 或仓库技能 | [文档技能](.agents/skills/alonabot-docs/SKILL.md) | 权威单一、链接与锚点有效 |
| 编写官方插件、Adapter、Agent 或示例 | [组件开发文档](https://alonabot.github.io/docs/tutorial/project)、[Adapter 开发](https://alonabot.github.io/docs/develop/adapter)、[消息模型](docs/reference/message/model.md)、[出站消息](docs/reference/message/outbound.md)、[Session 与调用](docs/reference/protocol/session.md) | 依赖、存储与常驻内存符合指南 |
| 构建、依赖、生成代码 | [代码生成](docs/agent/development/codegen.md)、[准备环境](docs/agent/development/environment.md)、[依赖管理](docs/agent/development/dependency-approval.md) | 按需运行 `go generate ./...`、`go test`、`go build ./...` |
| 打包与发布 | [发行维护](docs/agent/releasing.md) | 发布授权与版本记录 |

## 工作约定

- commit message 按[贡献指南](CONTRIBUTING.zh-CN.md#提交-pr)使用 `type(scope): 中文摘要`，破坏性变更用 `type(scope)!: 中文摘要` 并在正文独立一行写 `BREAKING CHANGE: ` 说明影响。
- 先读取受影响实现、调用方和当前 diff，保留用户已有改动；Git 写操作使用独立 worktree，提交、推送、合并和发布按本次明确授权执行。
- ADR、spec、goal、计划及历史验收资料在本机维护区维护，CI 拒绝它们进入 main；凭据、运行数据和临时文件留在本机。
- 验证与改动规模匹配，不把 fixture、模拟服务或交叉编译结果记成真实平台的验证，见[按影响范围选择测试](docs/agent/development/verification.md#按影响范围选择测试)。
