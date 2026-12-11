# AlonaBot 编码规范

本文是 Core、SDK、协议与示例代码的编码和测试提交规则，PR 审查按本文检查。贡献流程见[贡献指南](../../../CONTRIBUTING.zh-CN.md)，模块边界见[架构地图](../architecture/README.md)。

## 风格基线

- Go 代码遵循 [Google Go Style Guide](https://google.github.io/styleguide/go/)，包括 [Style Decisions](https://google.github.io/styleguide/go/decisions) 和 [Best Practices](https://google.github.io/styleguide/go/best-practices)。可用时加载 `go-google-style-guide`、`go-google-style-decisions` 和 `go-google-best-practices` 技能。
- 注释以[包文档与注释](comments.md)为准，`sdk/` 使用英文，其他目录使用简体中文。所有具名函数和方法（含私有）都写准确的职责注释，匿名回调按需写局部说明，无需独立文档注释。有意义的多阶段流程写 step 注释。
- 代码要让只有 Go 基础的工程师也能读懂：清楚优先于简短，不炫技，不为将来可能的需求预留抽象。
- 使用 `go.mod` 指定的 Go 版本和 `gofmt`。

## 如何应用和审查

- 新增文件完整遵守以上规则。修改已有文件时，补齐本次触及部分的注释；全库补齐是独立任务，不夹带在功能改动里。
- `gofmt`、[注释检查](../../../scripts/commentcheck/main.go)、[golangci-lint](../../../.golangci.yml)、编译和生成一致性由工具检查，golangci-lint 只拦截相对 `origin/main` 新增的问题。注释检查覆盖 step 注释的编号与空行、函数和方法的文档注释不写「X 是……」定义句、文档注释不以「用于」等开头、导出声明的文档注释以标识符开头；提交前钩子运行同一组检查，安装见[开发指南](../development/verification.md#验证改动)。命名、注释和测试范围由审查者按本目录的规范（注释见[包文档与注释](comments.md)）检查。CI 通过不代表这些规则自动满足。
- 只改注释时，检查内容、格式和引用即可。涉及 `go:generate`、build tag 等会被工具读取的注释时，验证实际的使用方。

## 本目录

| 页面 | 内容 |
| --- | --- |
| [`naming.md`](naming.md) | 领域术语、命名规则与命名常量 |
| [`code-structure.md`](code-structure.md) | 按职责分文件，业务函数不掺入追踪等附加功能，只在信任边界校验 |
| [`comments.md`](comments.md) | 包文档、文档注释、SDK 英文注释与用法代码、step 注释与空行 |
| [`logging-output.md`](logging-output.md) | slog 默认 Logger 与英文程序输出 |
| [`state-store.md`](state-store.md) | Core 状态库经 GORM 读写，DDL 用 go:embed 读入 |
| [`compatibility.md`](compatibility.md) | 状态库迁移与公开接口的版本规则 |
| [`protocol-evolution.md`](protocol-evolution.md) | 协议版本、帧、会话与调用行为，以及改 `.proto` 的纪律 |
| [`tests.md`](tests.md) | 只提交集成测试、协议编号检查与 SDK 的 `Example` |
