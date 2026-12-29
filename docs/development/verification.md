# 验证改动

本页说明提交前钩子、按影响范围选择的检查、已有测试入口、CI 与跨平台验证，面向提交 Core、SDK 与协议改动的贡献者。
更新时机：钩子、CI 门禁或测试入口变化时。

仓库根的 [`.pre-commit-config.yaml`](../../.pre-commit-config.yaml) 在提交时对暂存的 Go 文件运行 `gofmt -w` 与 `go run ./scripts/commentcheck -fix`（自动补正 step 注释的空行，并报告其余注释问题），再运行 `golangci-lint run`。

安装方式见贡献指南的[安装提交钩子](../../CONTRIBUTING.zh-CN.md#安装提交钩子)，其中涵盖全局 `core.hooksPath` 场景。

钩子修改了文件时提交会中止，检查改动后重新暂存并提交。CI 运行同样的检查，`commit-msg` 与 CI 复用提交消息校验。

## 工具检查与人工审查

`gofmt`、[注释检查](../../scripts/commentcheck/main.go)、[golangci-lint](../../.golangci.yml)、编译和生成一致性由工具检查，golangci-lint 只拦截相对 `origin/main` 新增的问题。[文档检查](../../scripts/doccheck/main.go)核对链接、锚点、写出的文件路径和数据表清单，移动文件或改标题后运行 `go run ./scripts/doccheck`。命名、注释和测试范围由审查者检查，CI 通过不代表这些规则自动满足。

## 按影响范围选择测试

按[测试提交规则](../standards/tests.md#测试提交规则)，根据实际行为风险和仍适用于当前实现、输入与相关环境的证据，选择补足缺口的最小充分检查。文档和普通注释只检查 diff 内容（含代码块及命令）、格式，并运行 `go run ./scripts/doccheck`；影响工具行为的注释（如 `go:generate`、build tag）检查实际使用方。创建 worktree 或完成一个阶段无需重跑全套测试；仅在新改动、失败或实质验证缺口出现时，重跑或扩大受影响的检查。

- 并发、锁、取消和生命周期相关的改动，用 `-race` 跑相关的包。
- 改动公开协议或跨包接口时检查受影响的两端；改动协议定义或生成源时检查生成一致性。
- 本地全仓测试和五平台构建仅在影响范围需要这些证据时运行。

例如修改 Router 时，按影响范围选择：

```fish
git diff --check
go vet ./internal/core/router
go test -race ./internal/core/router
```

## 已有测试入口

修改相关实现时，对应的已有测试与验证方式：

- 库模式公开入口：`embedded/embedded_test.go` 的 `TestLibraryLifecycle`。
- Core 装配、组件安装与管理入口用本地测试验证。
- 开发 CLI 与热部署：`tests/e2e/`。
- Adapter 调试目录与调用：`go test -race ./internal/core/adapter/remote -run '^TestDebugAdapter$'`。
- 插件测试套件：`go test -race -count=2 ./plugintest/... ./examples/plugins/...`；连接运行中 Core 的链路见 `plugintest/debug_test.go`，LLM 替身见 `plugintest/llm_test.go`。

## Go CI 与完整检查

PR 与手动、发布运行各执行哪些检查见 [GitHub Actions](github-actions.md)。WebUI 独立仓的 CI 另执行前端类型检查与构建。

需要本地完整检查的实际影响范围确定后，才执行：

```fish
go build ./...
go vet ./...
go test -race ./...
uv run --no-project python scripts/integration.py --race
```

## WebUI 验证

公共页面套件和资源装配由 WebUI 维护，扩展 HTML 只引用自己的业务资源，脚本与样式的修改和验证见 [WebUI 开发指南](https://github.com/AlonaBot/alonabot-webui/blob/main/docs/development.zh-CN.md)。改变页面声明或资源引用时，运行 `go test ./examples/plugins/showcase`，并按需用本地测试启动完整 Core 检查资源访问规则，在本仓验证 showcase/Core HTTP 资源交付。

WebUI iframe 中的关键交互、语言与主题检查由 WebUI 仓库负责。

## 跨平台验证

跨平台修改按受影响的平台行为核对真实运行与交叉构建。发行目标见[构建参数](releasing.md#构建参数)；fixture、模拟服务、交叉构建与平台实跑的结果按实际执行范围记录，现有结果见[发布说明](../../changelog/v0.1.0/zh-CN.md#added)。真实 Telegram 或付费 Provider 的业务验证由各组件仓库负责，并使用授权的测试凭据。
