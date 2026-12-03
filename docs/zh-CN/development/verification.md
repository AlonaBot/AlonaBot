# 验证改动

仓库根的 [`.pre-commit-config.yaml`](../../../.pre-commit-config.yaml) 在提交时对暂存的 Go 文件运行 `gofmt -w` 与 `go run ./scripts/commentcheck -fix`（自动补正 step 注释的空行，并报告其余注释问题），再运行 `golangci-lint run`。安装 [pre-commit](https://pre-commit.com/) 与 golangci-lint 后在仓库根执行一次 `pre-commit install`；钩子修改了文件时提交会中止，检查改动后重新暂存并提交。CI 运行同样的检查。

根据改动影响选择检查，不重复运行已有效通过的无关检查：

```fish
git diff --check
# 例如修改 Router 时：
go vet ./internal/core/router
go test -race ./internal/core/router
```

PR 的 Go CI 包括格式、注释检查、生成一致性、`go vet ./...`、`golangci-lint run`（只报告相对 `origin/main` 新增的问题）、受影响包的普通测试和 `go build ./...`。完整门禁只在手动触发和发布流程中执行；race 测试、Core CLI 端到端测试、平台构建和发行检查拆成独立 job 并行运行。命令以[工作流](../../../.github/workflows/ci.yml)为准。WebUI 独立仓的 CI 另执行前端类型检查与构建。手动需要完整检查时执行：

```fish
go build ./...
go vet ./...
go test -race ./...
uv run --no-project python scripts/integration.py --race
```

公共页面套件和资源装配由 WebUI 维护，扩展 HTML 只引用自己的业务资源，脚本与样式的修改和验证见 [WebUI 开发指南](https://github.com/AlonaBot/alonabot-webui/blob/main/docs/development.zh-CN.md)。改变页面声明或资源引用时，运行 `go test -race ./internal/app -run TestWebUIComponents` 与 `go test ./examples/plugins/showcase`，在本仓验证 showcase/Core HTTP 资源交付。WebUI iframe 中的关键交互、语言与主题检查由 WebUI 仓库负责。文档修改检查链接、锚点、代码块和实际命令。

跨平台修改同时核对真实运行与交叉构建。五个发行目标为 linux/amd64、linux/arm64、windows/amd64、darwin/amd64、darwin/arm64；构建结果与平台实跑结果分别记录，现有结果见[发布说明](../../../changelog/v0.1.0/zh-CN.md#added)。真实 Telegram 或付费 Provider 的业务验证由各组件仓库负责，并使用授权的测试凭据。
