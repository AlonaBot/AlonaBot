# Development runs and hot reload

Build CLI first: `go build -o bin/alonabot ./cmd/alonabot`. From the repository root, get a reply in three steps (fish):

1. Create project: `bin/alonabot init ./alonabot-plugin-hello`.
2. Run: `bin/alonabot run ./alonabot-plugin-hello`.
3. Enter `/hello` in the same terminal for `Hello AlonaBot`; Ctrl-C stops Core.

Development directories enable reload by default. Change source and send `/hello` again to observe new replies; `--reload=false` disables it.

See the [devbot tutorial](../../../examples/devbot/README.md) for loopback injection, configuration, hot reload and same-process debugging.

Full component-author usage lives on the documentation site: commands and flags in the [CLI reference](https://alonabot.github.io/en/docs/reference/cli), plugin tests in [Testing](https://alonabot.github.io/en/docs/tutorial/testing) and [Advanced testing](https://alonabot.github.io/en/docs/advanced/testing), and in-process runs under [In-process operation](https://alonabot.github.io/en/docs/internals/architecture#in-process-operation).

When changing the related implementation, the integration tests are:

- Library-mode public entry: `TestLibraryLifecycle` in `embedded/embedded_test.go`; assembly, internal services, candidates and WebUI: `internal/app/`; development CLI and hot reload: `tests/e2e/`.
- Adapter debug catalog and calls: `go test -race ./internal/core/adapter/remote -run '^TestDebugAdapter$'`.
- Plugin test suite: `go test -race -count=2 ./plugintest/... ./examples/plugins/...`; the running-Core path is in `plugintest/debug_test.go` and the LLM double in `plugintest/llm_test.go`.
