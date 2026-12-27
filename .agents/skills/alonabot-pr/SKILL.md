---
name: alonabot-pr
description: 准备、创建或更新 AlonaBot PR，或诊断其 GitHub Actions 时使用；核对授权、当前 head 的检查和模板，不执行隐含的合并、发布或生产验证。
---

# 交付 AlonaBot PR 与检查 CI

本技能负责 PR 范围、GitHub 自动化边界和当前提交的交付证据。流程以[贡献流程](../../../CONTRIBUTING.zh-CN.md#提交-pr)为准，实际检查读取 [.github/workflows](../../../.github/workflows)。

## 发布前核对范围

核对仓库、base、head、独立 worktree 与最终 diff，确认只包含该任务和必要的相邻调整。用户未明确要求时不 commit 或 push；创建 PR 的要求授权该 PR 必需的提交与推送，但不授权 merge、tag、release、分支保护或生产 secret。

commit 与 squash 消息按[贡献流程](../../../CONTRIBUTING.zh-CN.md#提交-pr)书写，破坏性变更的 `BREAKING CHANGE:` 写在正文独立一行。按 [PR 模板](../../../.github/PULL_REQUEST_TEMPLATE.md)填写实际变更、验证与兼容性风险，只勾选事实成立的确认项。临时正文与本地测试放在被忽略的位置，不夹带到提交中。CI 拒绝的个人维护资料路径以 [Quality gate](../../../.github/workflows/ci.yml) 的 `Check main file scope` 为准（见 [GitHub Actions](../../../docs/agent/development/github-actions.md)），这些资料在本机维护区维护。

## 创建并读取当前检查

有授权时推送专用分支并创建或更新 PR，不 force-push。用已认证的 `gh` 核对结果 URL 和当前 head SHA：

```sh
gh pr checks PR_NUMBER --repo AlonaBot/AlonaBot
gh run view RUN_ID --repo AlonaBot/AlonaBot --json event,headSha,status,conclusion,jobs,url
gh run view RUN_ID --repo AlonaBot/AlonaBot --log-failed
```

按当前 head 核对 `Repository checks`、`PR checks` 和非草稿 PR 的 `PR description`，合并前确认分支与 main 同步。`PR checks` 汇总仓库检查和按路径选择的 `Code checks`。区分成功、跳过、等待和失败，跳过的测试按未运行记录。需要 race、端到端或跨平台证据时，按[分阶段检查](../../../docs/agent/development/github-actions.md)核对手动运行或发布运行的对应 job。

获准发版后按[发行维护](../../../docs/agent/releasing.md)核对同一标签的质量检查、五平台归档、草稿及双架构镜像。全部通过后等待指定维护者本人在 `release-approval` 批准。分别报告待审批、镜像推送和 Release 公开状态。

## 修复 CI 的实际原因

先读 workflow 和它执行的脚本，定位首个因果错误及 run、attempt 和 SHA。区分代码失败、环境缺失和基础设施故障；只有改动或明确的基础设施问题才值得重跑，不用重试掩盖确定性故障。

`pull_request_target` 工作流不执行 PR 代码；`PR metadata` 用受信 base 校验标题、正文和新增提交消息。产品检查保持只读权限、无生产凭据，不为了通过 CI 放宽依赖、停止预算或信任边界。

交付 PR URL、当前检查结果和仍影响合并的事项。权限或 API 错误与产品失败分开说明。
