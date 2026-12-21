---
name: alonabot-develop
description: 实现、诊断、重构或设计 AlonaBot 的 Go 代码时使用；先确定所有者、调用者与兼容性，再做最小而完整的修改，不夹带无关重构。
---

# 开发 AlonaBot

本技能把需求落实到现有 Core、SDK 或协议的所有者。规则以仓库公共文档为准：[AGENTS.md](../../../AGENTS.md) 的硬规则与其链接的规范页、[模块与职责](../../../docs/agent/architecture/modules.md)、[代码组织](../../../docs/agent/standards/code-structure.md)与[贡献流程](../../../CONTRIBUTING.zh-CN.md)。

## 确定责任和完成条件

读取需求、受影响实现、调用者、已有测试与当前 diff，确认分支和基线；Git 写操作使用独立 worktree。用[模块与职责](../../../docs/agent/architecture/modules.md)与[依赖方向](../../../docs/agent/architecture/dependencies.md#依赖方向)确定负责的模块和允许的 import 边，用 [Protobuf 定义](../../../contracts/proto/alonabot/v1)与各指南确认现行行为。

对 Bug 先追踪输入、责任层和可复现失败；对新行为明确使用者、可观察结果和兼容性影响。现行行为与需求冲突时先向维护者说明，不改测试或文档迁就未接受的行为。

## 在一个所有者内完成修改

代码风格遵循 Google Go Style Guide（可用时加载 `go-google-style-guide`、`go-google-style-decisions`、`go-google-best-practices`），命名使用[术语表](../../../docs/agent/concepts/glossary.md)中的术语；校验位置见[边界校验](../../../docs/agent/standards/code-structure.md#只在边界做检查不做防御性编程)。优先已有机制、具体类型和标准库。类型、方法与常量按职责就近放置，连接、锁和状态机留在实现所有者。新增跨包边时先核对架构表，并同步修改它。

修改协议按[协议演进规则](../../../docs/agent/standards/protocol-evolution.md)只编辑 `.proto` 或生成器，再按[代码生成](../../../docs/agent/development/codegen.md)运行 `go generate ./...`。注意 Session 身份、就绪门禁、父调用权限、payload 与 error、停止预算、进程树与锁的顺序；这些机制变化时核查双方调用者及真实失败路径。内部签名或语义变化时同步全部调用方；已发布接口与持久化数据按[版本与兼容性](../../../docs/agent/standards/compatibility.md#版本与兼容性)维护。

通读受影响的文件和完整函数，按[代码组织](../../../docs/agent/standards/code-structure.md#按职责分文件)核对状态归属与决策位置。按[注释技能](../alonabot-code-commenting/SKILL.md)检查包文档、导出声明和字段，写明私有函数与方法隐藏的调用约束，并按执行顺序标出阶段。新依赖按[依赖管理](../../../docs/agent/development/dependency-approval.md)取得批准；限额、重试、降级的依据与可调参数登记见[限额与故障处理](../../../docs/agent/standards/code-structure.md#限额与故障处理)。

## 验证并交付

按[测试技能](../alonabot-test/SKILL.md)选择最小有效证据，同步受影响的调用者、fixture、示例和文档。跨模块大改动独立审查，按[审查技能](../alonabot-review/SKILL.md)检查最终 diff。

交付说明位置、实际行为、命令结果和未运行项。实现完成不等于已获 commit、push、PR 或 merge 授权；创建 PR 时再使用 [PR 技能](../alonabot-pr/SKILL.md)。
