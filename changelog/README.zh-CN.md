# 更新日志

每个版本目录包含 `en.md` 与 `zh-CN.md`。日常变更写入 `unreleased/`；发行准备时整理到对应版本目录。条目说明用户可见的变化，按 Added、Changed、Deprecated、Removed、Fixed、Security 分类，省略空分类，在条目末尾用括号列出相关 PR 的编号链接，句末标点后空一格再写括号，例如 `修复登录问题。 (#115)`。

每个仓库的更新日志只记录本仓库交付的变化。其他组件的版本、功能与修复由其各自仓库维护。依赖或组件影响本仓库功能的使用时，只说明该操作所需的条件。

每条用完整句先写用户或开发者现在能做什么、行为有何变化。能帮助读者定位时再写 API 名称；实现细节放在关联 PR。确实要改命令、配置或组件时，在对应条目写清谁需要操作、怎么做。常规部署步骤留在部署指南；无需操作的变更直接写结果。

每份 `v<SemVer>/{en,zh-CN}.md` 采用 Keep a Changelog 单版本格式，以 `## [<SemVer>] - YYYY-MM-DD` 和实际发行日期开头，分类使用 `###`。源文件保留版本标题，Core API 从中提取版本与日期。GitHub Release 生成器将其替换为 `## English`、`## 简体中文`，版本由 Release 顶部标题展示。

执行 `go run ./scripts/release-notes --version 0.1.0`，按英文、简体中文顺序生成正文并去掉 HTML 注释。`scripts/dist` 将同一正文写到 `release-notes.md`。创建 GitHub Release 时用 `--notes-file` 读取该文件。更正已发布的说明时，先合入源文案，再用同一份内容重新生成并同步 GitHub Release 正文。

[English](README.md) · [v0.8.0](v0.8.0/zh-CN.md) · [v0.7.0](v0.7.0/zh-CN.md) · [v0.6.1](v0.6.1/zh-CN.md) · [v0.6.0](v0.6.0/zh-CN.md) · [v0.1.0](v0.1.0/zh-CN.md) · [发行维护](../docs/development/releasing.md)
