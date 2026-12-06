# Verify changes

The root [`.pre-commit-config.yaml`](../../../.pre-commit-config.yaml) runs `gofmt -w` and `go run ./scripts/commentcheck -fix` on staged Go files at commit time (blank lines around step comments are fixed; other comment problems are reported), then `golangci-lint run`. Follow [Install commit hooks](../../../CONTRIBUTING.md#install-commit-hooks) in the contributing guide, which covers a global `core.hooksPath`. When a hook modifies files the commit stops; review the changes, stage them and commit again. CI runs the same checks, and `commit-msg` shares commit-message validation with CI.

Following the [test submission rules](../standards/tests.md#test-submission-rules), select the smallest sufficient checks to close evidence gaps based on actual behavioral risks and evidence that still applies to the current implementation, inputs and relevant environment. For documentation and ordinary comments, check diff content (including code blocks and commands), formatting, links and anchors only; for comments that affect tools, verify their actual consumers. Creating a worktree or completing a stage requires no full-suite rerun; rerun or widen relevant checks only for new changes, failures or substantive evidence gaps.

For example, when changing Router, select applicable checks:

```fish
git diff --check
go vet ./internal/core/router
go test -race ./internal/core/router
```

PR Go CI runs formatting, the comment check, generation, `go vet ./...`, `golangci-lint run` (only issues new relative to `origin/main`), affected-package tests and `go build ./...`. Manual dispatch and releases run the complete gate; race tests, Core CLI end-to-end tests, platform builds and release checks run as separate jobs. [The workflow](../../../.github/workflows/ci.yml) is authoritative. WebUI's separate CI also type-checks/builds the frontend. Run these commands only when the actual scope requires a full local check:

```fish
go build ./...
go vet ./...
go test -race ./...
uv run --no-project python scripts/integration.py --race
```

The WebUI owns shared page resources and their injection; extension HTML references only its business assets. See the [WebUI development guide](https://github.com/AlonaBot/alonabot-webui/blob/main/docs/development.md) for script and style changes. For page declarations or resource references, run `go test -race ./internal/app -run TestWebUIComponents` and `go test ./examples/plugins/showcase` to verify showcase/Core HTTP resource delivery in this repository. The WebUI repository owns iframe interaction, language and theme checks.

For cross-platform changes, select actual runtime checks and cross-builds according to affected platform behavior. Five targets: linux/amd64, linux/arm64, windows/amd64, darwin/amd64, darwin/arm64. Record fixture, mock service, cross-build and actual platform run results according to what each check exercised; current results are in [release notes](../../../changelog/v0.1.0/en.md#added). Component repositories own real Telegram and paid Provider business checks, using authorized test credentials.
