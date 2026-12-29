# AlonaBot 编码规范

本目录规定 Core、SDK、协议与示例代码的写法，以及哪些测试可以提交，面向编写和审查代码的贡献者。
更新时机：新增、改名或删除本目录的页面时；采用的风格指南、Go 版本或适用范围变化时。

PR 审查按本目录检查。贡献流程见[贡献指南](../../CONTRIBUTING.zh-CN.md)，模块边界见[架构地图](../architecture/README.md)。

## 风格基线

- 遵循 [Google Go Style Guide](https://google.github.io/styleguide/go/)，包括 [Style Decisions](https://google.github.io/styleguide/go/decisions) 和 [Best Practices](https://google.github.io/styleguide/go/best-practices)。可用时加载 `go-google-style-guide`、`go-google-style-decisions` 和 `go-google-best-practices` 技能。
- 使用 `go.mod` 指定的 Go 版本和 `gofmt`。
- 代码要让只有 Go 基础的工程师也能读懂：清楚优先于简短，不炫技，不为将来可能的需求预留抽象。
- 注释按[包文档与注释](comments.md)写，`sdk/` 用英文，其他目录用简体中文。

## 新增与修改文件

- 新增的文件完整遵守编码规范。
- 修改已有文件时，补齐本次触及部分的注释。
- 补齐全仓库的注释是独立任务，不夹带在功能改动里。

## 本目录

| 页面 | 内容 |
| --- | --- |
| [`naming.md`](naming.md) | 命名规则与命名常量 |
| [`code-structure.md`](code-structure.md) | 文件划分、接口、输入校验、资源释放、错误与限额 |
| [`comments.md`](comments.md) | 包文档、文档注释、SDK 英文注释与 step 注释 |
| [`logging-output.md`](logging-output.md) | 日志的写法与归属，程序输出的语言 |
| [`state-store.md`](state-store.md) | 用 GORM 读写 Core 状态库 |
| [`compatibility.md`](compatibility.md) | 状态库迁移与公开接口的兼容规则 |
| [`protocol-evolution.md`](protocol-evolution.md) | 修改 `.proto` 的规则 |
| [`tests.md`](tests.md) | 哪些测试可以提交，其余测试写在哪里 |
