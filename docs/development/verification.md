# 验证改动

本页说明提交前会自动检查什么，以及怎样按改动选择需要运行的检查，面向提交 Core、SDK 与协议改动的贡献者。
更新时机：提交钩子、检查工具或测试入口变化时。

提交时，[`.pre-commit-config.yaml`](../../.pre-commit-config.yaml) 对暂存的 Go 文件依次运行：

1. `gofmt -w`。
2. `go run ./scripts/commentcheck -fix`，修正 step 注释的空行，报告其余注释问题。
3. `golangci-lint run`。

钩子修改了文件时提交会中止。检查改动，重新暂存后再提交。提交消息由 `commit-msg` 钩子校验。安装方式见[安装提交钩子](../../CONTRIBUTING.zh-CN.md#安装提交钩子)。

## 工具检查与人工审查

| 由工具检查 | 工具 |
| --- | --- |
| 格式 | `gofmt` |
| 注释格式 | [`commentcheck`](../../scripts/commentcheck/main.go) |
| 静态分析，只报告相对 `origin/main` 新增的问题 | [`golangci-lint`](../../.golangci.yml) |
| 文档中的链接、锚点、文件路径和数据表清单 | [`doccheck`](../../scripts/doccheck/main.go) |

命名、注释内容和测试范围由审查者检查。CI 通过不代表这些规则已经满足。

## 按影响范围选择测试

选择能证明这次改动的最少检查：

- **先看缺什么证据。** 之前的结果仍适用于当前实现、输入和环境时，直接使用，不重跑。
- **什么时候重跑或扩大范围**：有新的改动、检查失败，或发现没有验证到的行为。创建 worktree 或完成一个阶段不是重跑的理由。
- **哪些测试需要提交**，见[测试提交规则](../standards/tests.md#测试提交规则)。

| 改动 | 检查 |
| --- | --- |
| 文档、普通注释 | 读一遍 diff，包括其中的代码和命令，再运行 `git diff --check` 与 `go run ./scripts/doccheck` |
| 影响工具的注释，例如 `go:generate`、build tag | 运行读取它的工具 |
| 并发、锁、取消、生命周期 | 用 `-race` 测试相关的包 |
| 公开协议、跨包接口 | 检查两端 |
| 协议定义、生成源 | 检查[生成结果](codegen.md)是否一致 |
| 平台相关代码 | 为受影响的平台交叉构建，需要时在真实平台运行 |

例如修改 Router：

```fish
git diff --check
go vet ./internal/core/router
go test -race ./internal/core/router
```

改动确实影响整个仓库时，才在本地运行全部检查：

```fish
go build ./...
go vet ./...
go test -race ./...
uv run --no-project python scripts/integration.py --race
```

PR 上的 CI 不运行端到端测试、race 测试和其他平台的构建，见 [GitHub Actions](github-actions.md)。

### 如实记录结果

fixture、模拟服务、交叉构建和真实平台运行是不同的证据，分别记录。交叉构建通过不能写成「在该平台验证通过」。

真实平台和付费模型的业务验证由各组件仓库负责，使用获准的测试凭据。

## 已有测试入口

| 修改的内容 | 测试 |
| --- | --- |
| `embedded` | `embedded/embedded_test.go` 的 `TestLibraryLifecycle` |
| 开发 CLI 与热重载 | `tests/e2e/`，见[端到端测试](official-components.md#core-cli-端到端测试) |
| Adapter 调试目录与调用 | `go test -race ./internal/core/adapter/remote -run '^TestDebugAdapter$'` |
| `plugintest` | `go test -race -count=2 ./plugintest/... ./examples/plugins/...` |
| 页面声明或资源引用 | `go test ./examples/plugins/showcase`，需要时用本地测试启动完整 Core 检查资源访问 |
| Core 装配、组件安装与管理入口 | 写本地测试 |

WebUI 的页面套件、交互、语言与主题由 [WebUI 仓库](https://github.com/AlonaBot/alonabot-webui/blob/main/docs/development.zh-CN.md)验证。
