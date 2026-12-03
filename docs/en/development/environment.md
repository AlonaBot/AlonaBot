# Environment and CLI version

## Prepare the environment

| Tool | Version | Needed for |
| --- | --- | --- |
| Go | 1.27.1; see `go.mod` | Go development/component builds |
| protoc | 36.0, printing `libprotoc 36.0` | Regeneration after `.proto` changes |
| protoc-gen-go | v1.36.12, managed by `go.mod`'s `tool` directive | Protocol generation; no global installation |
| Node | 26.5.1; see WebUI `package.json` | Official WebUI frontend development |
| npm | Bundled with Node | Installing dependencies from the frontend lockfile |

macOS development uses asdf for Go/Node; other platforms also need matching versions. Documentation-only changes need no complete runtime setup.

```fish
git clone https://github.com/AlonaBot/AlonaBot.git
cd AlonaBot
go mod download
go build -o bin/alonabot ./cmd/alonabot
```

Existing examples reuse the repository's module/resources without an external project or model credentials:

```fish
bin/alonabot run ./examples/plugins/lifecycle --data-dir ./data
```

Enter `/ping` in the same terminal for `pong`; Ctrl-C stops normally. Parallel Core instances need separate data directories/listener ports. See [Core settings](../reference/management/settings.md#core-settings-and-http-entry-point) for first authentication/listener settings.

The example marks `/ping` with `.Menu()` for automatic chat menus on supported Adapters; unmarked commands remain callable. See [command menus](https://alonabot.github.io/en/docs/tutorial/commands#platform-command-menus) for manual control.

## Query the CLI version

After building the CLI, run `bin/alonabot --version`. An ordinary source build prints:

```text
alonabot version dev
https://github.com/AlonaBot/AlonaBot
```

Release builds inject the version and UTC build date through `-ldflags`; for example:

```fish
go build -ldflags '-X main.version=v0.3.0 -X main.buildDate=2026-11-23' -o bin/alonabot ./cmd/alonabot
bin/alonabot --version
```

```text
alonabot version 0.3.0 (2026-11-23)
https://github.com/AlonaBot/AlonaBot/releases/tag/v0.3.0
```

The version accepts an optional leading `v`; output omits it and Release links include it. An empty build date omits the parenthesized date. `--version` writes to stdout and exits with status 0 before parsing tuning parameters or starting Core. The distribution script injects both fields automatically and retains the existing Core API version injection.
