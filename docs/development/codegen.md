# 代码生成

本页说明哪些文件由生成器产生、怎样重新生成，面向修改协议或更新日志的贡献者。
更新时机：新增生成器，或生成器的输入、输出变化时。

生成的文件不手工修改。修改源文件或生成器后，在仓库根目录运行：

```fish
go generate ./...
```

源文件与生成结果一起提交。

| 源文件 | 生成结果 | 生成器 |
| --- | --- | --- |
| `contracts/proto/alonabot/v1/*.proto` | `contracts/pb/` | `contracts/internal/protocgen` |
| `changelog/v<版本>/{en,zh-CN}.md` | `internal/core/changelog/changelog_core.go` | `internal/core/changelog/changelog_generate.go` |

- **协议**：生成前核对 protoc 的版本，版本见[准备环境](environment.md#准备环境)。`protoc-gen-go` 由 `go tool` 提供，不需要安装。修改字段的规则见[协议演进规则](../standards/protocol-evolution.md)。
- **更新日志**：只收录正式版本，不包括 `changelog/unreleased/`。发行时的整理步骤见[固定源码与发行说明](releasing.md#固定源码与发行说明)。
