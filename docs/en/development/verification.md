# Verify changes

The root [`.pre-commit-config.yaml`](../../../.pre-commit-config.yaml) runs `gofmt -w` and `go run ./scripts/commentcheck -fix` on staged Go files at commit time (blank lines around step comments are fixed; other comment problems are reported), then `golangci-lint run`. After installing [pre-commit](https://pre-commit.com/) and golangci-lint, run `pre-commit install` once in the repository root. When a hook modifies files the commit stops; review the changes, stage them and commit again. CI runs the same checks.

Choose checks by impact; reuse valid results without repeating unrelated checks:

```fish
git diff --check
# 例如修改 Router 时：
go vet ./internal/core/router
go test -race ./internal/core/router
```

PR Go CI runs formatting, the comment check, generation, `go vet ./...`, `golangci-lint run` (only issues new relative to `origin/main`), affected-package tests and `go build ./...`. Manual dispatch and releases run the complete gate; race tests, Core CLI end-to-end tests, platform builds and release checks run as separate jobs. [The workflow](../../../.github/workflows/ci.yml) is authoritative. WebUI's separate CI also type-checks/builds the frontend. For a full manual check:

```fish
go build ./...
go vet ./...
go test -race ./...
uv run --no-project python scripts/integration.py --race
```

The WebUI owns shared page resources and their injection; extension HTML references only its business assets. See the [WebUI development guide](https://github.com/AlonaBot/alonabot-webui/blob/main/docs/development.md) for script and style changes. For page declarations or resource references, run `go test -race ./internal/app -run TestWebUIComponents` and `go test ./examples/plugins/showcase` to verify showcase/Core HTTP resource delivery in this repository. The WebUI repository owns iframe interaction, language and theme checks. For documentation, check links, anchors, code blocks and actual commands.

Cross-platform changes need actual runtime checks as well as cross-builds. Five targets: linux/amd64, linux/arm64, windows/amd64, darwin/amd64, darwin/arm64. Record builds separately from real runs; current results are in [release notes](../../../changelog/v0.1.0/en.md#added). Component repositories own real Telegram and paid Provider business checks, using authorized test credentials.
