# Go 风格基线

本页规定 Core、SDK、协议与示例 Go 代码遵循的风格基线及其适用范围，面向编写或审查 Go 代码的贡献者。
更新时机：采用的风格指南、Go 版本或适用范围变化时。

## 风格基线

- Go 代码遵循 [Google Go Style Guide](https://google.github.io/styleguide/go/)，包括 [Style Decisions](https://google.github.io/styleguide/go/decisions) 和 [Best Practices](https://google.github.io/styleguide/go/best-practices)。可用时加载 `go-google-style-guide`、`go-google-style-decisions` 和 `go-google-best-practices` 技能。
- 注释以[包文档与注释](comments.md)为准，`sdk/` 使用英文，其他目录使用简体中文。所有具名函数和方法（含私有）都写准确的职责注释，匿名回调按需写局部说明，无需独立文档注释。有意义的多阶段流程写 step 注释。
- 代码要让只有 Go 基础的工程师也能读懂：清楚优先于简短，不炫技，不为将来可能的需求预留抽象。
- 使用 `go.mod` 指定的 Go 版本和 `gofmt`。

## 新增与修改文件

新增文件完整遵守编码规范。修改已有文件时，补齐本次触及部分的注释；全库补齐是独立任务，不夹带在功能改动里。
