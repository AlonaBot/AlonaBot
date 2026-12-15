# AlonaBot 编码规范

本目录是 Core、SDK、协议与示例代码的编码和测试提交规则，PR 审查按本目录检查；本页同时规定各页共用的 Go 风格基线及其适用范围。贡献流程见[贡献指南](../../../CONTRIBUTING.zh-CN.md)，模块边界见[架构地图](../architecture/README.md)。
更新时机：新增、改名或删除本目录的页面时；采用的风格指南、Go 版本或适用范围变化时。

## 风格基线

- Go 代码遵循 [Google Go Style Guide](https://google.github.io/styleguide/go/)，包括 [Style Decisions](https://google.github.io/styleguide/go/decisions) 和 [Best Practices](https://google.github.io/styleguide/go/best-practices)。可用时加载 `go-google-style-guide`、`go-google-style-decisions` 和 `go-google-best-practices` 技能。
- 注释以[包文档与注释](comments.md)为准，`sdk/` 使用英文，其他目录使用简体中文。所有具名函数和方法（含私有）都写准确的职责注释，匿名回调按需写局部说明，无需独立文档注释。有意义的多阶段流程写 step 注释。
- 代码要让只有 Go 基础的工程师也能读懂：清楚优先于简短，不炫技，不为将来可能的需求预留抽象。
- 使用 `go.mod` 指定的 Go 版本和 `gofmt`。

## 新增与修改文件

新增文件完整遵守编码规范。修改已有文件时，补齐本次触及部分的注释；全库补齐是独立任务，不夹带在功能改动里。

## 本目录

| 页面 | 内容 |
| --- | --- |
| [`naming.md`](naming.md) | 领域术语、命名规则与命名常量 |
| [`code-structure.md`](code-structure.md) | 文件划分、SQL 文件、接口设计、业务边界、边界校验、资源释放与错误限额 |
| [`comments.md`](comments.md) | 包文档、文档注释、SDK 英文注释与用法代码、step 注释与空行 |
| [`logging-output.md`](logging-output.md) | slog 默认 Logger 与英文程序输出 |
| [`state-store.md`](state-store.md) | Core 状态库经 GORM 读写，DDL 用 go:embed 读入 |
| [`compatibility.md`](compatibility.md) | 状态库迁移与公开接口的版本规则 |
| [`protocol-evolution.md`](protocol-evolution.md) | 协议版本与改 `.proto` 的字段号纪律 |
| [`tests.md`](tests.md) | 只为核心契约提交测试，功能行为用本地测试 |
