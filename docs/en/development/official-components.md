# Official component development

Component source and Go/npm locks live in their own repositories:

| Component | Development entry point |
| --- | --- |
| WebUI | [Source development](https://github.com/AlonaBot/alonabot-webui/blob/main/docs/development.md) |
| Agent | [alonabot-agent](https://github.com/AlonaBot/alonabot-agent) |
| Telegram | [alonabot-adapter-telegram](https://github.com/AlonaBot/alonabot-adapter-telegram) |
| OneBot 11 | [alonabot-adapter-onebot11](https://github.com/AlonaBot/alonabot-adapter-onebot11) |

Run `alonabot check .`, `alonabot run .` or `alonabot pack .` in a component project. Core and SDK share the root module; `tests/go.mod` runs Core CLI end-to-end tests separately. Every test and verification entry point follows the [architecture dependency direction](../../zh-CN/architecture/dependencies.md#依赖方向). Application business tests run in their owning repositories.

`tests/go.mod` declares the Core dependency as the placeholder version `v0.0.0` and uses the current checkout through `replace => ..`; no remote version query runs and `go.mod` is not rewritten.

```fish
uv run --no-project python scripts/integration.py
# Select a CLI test:
uv run --no-project python scripts/integration.py --run '^TestDevelopmentConsole$' --race
# Core routing and options sources for the Agent role:
go test -race ./internal/app -run '^TestAgentServiceRouting$'
```

The integration entry point runs `tests/e2e` with peers built from repository examples and test sources. Run Core assembly integration tests directly with `go test ./internal/app`. Agent-role tests use minimal protocol peers to verify alias resolution, caller identity and private options sources. Bundled releases collect published component assets separately; `cmd/alonabot` contains production commands only.
