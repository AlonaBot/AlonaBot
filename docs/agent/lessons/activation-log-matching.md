# 组件激活检查依赖日志正文

本页记录这次超时的经过、漏检原因与现行防护，供修复同类问题或审查相关改动时对照。
更新时机：同类问题再次发生，或防护方式改变时。

## 摘要

组件已经启动，等待旧日志正文的端到端测试却报超时。

## 发生了什么

[#365](https://github.com/AlonaBot/AlonaBot/pull/365) 把 `plugin activated: …` 改成 `Component <id> started (…)`。端到端测试和发行脚本仍按旧正文识别激活。v0.5.0 的[发行检查](https://github.com/AlonaBot/AlonaBot/actions/runs/46419636593)中，`TestConfigApply` 等用例因此超时。

## 为什么没拦住

[#365 的 PR 检查](https://github.com/AlonaBot/AlonaBot/actions/runs/46351717400)跑了受影响的根模块包测试。当时只有改动 `tests/` 才会触发 `Run tests module`。#365 只改了根模块和文档，这一步被跳过。

## 现在靠什么防住

[#371](https://github.com/AlonaBot/AlonaBot/pull/371) 改用 JSON 日志的 `plugin_id`、`generation_id`、`mode` 和 `pid` 识别激活。[现行 CI](../../../.github/workflows/ci.yml) 会在 PR 改动这类 Core 代码时运行 `tests/` 模块的普通测试。带 `--race` 的完整端到端测试仍由手动运行和发行触发。

## 教训

日志正文写给人看，措辞会调整。程序靠它判断状态，就会在看似无关的改动里失效。规则见[日志规范](../standards/logging-output.md#日志用默认-logger依赖显式传递)。
