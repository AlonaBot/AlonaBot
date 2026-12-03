# Component installation

`run` and library mode (`embedded.Start`) share Core assembly in `internal/app`: CLI calls it directly, the `embedded` package provides a thin library wrapper. Management services install/start/stop components. CLI calls the API at `base_url`, automatically reads persistent credentials from `--data-dir`, connects directly to local listen and preserves base_url Host. Override the local connection address with `--admin-url`:

An existing regular-file positional argument to `install` selects that archive; other values locate a component ID in adjacent `packages/<component ID>/`, listing available official IDs if missing. Without an argument, author projects search `bin/`; other directories search themselves, also checking direct package subdirectories. Archive names select host assets; static WebUI uses `any/any`. Exactly one candidate installs; zero/multiple candidates print search paths/candidates and exit. Discovery is read-only; management API performs installation.

`--archive` explicitly selects an archive. Positional arguments, `--archive` and `--source` are mutually exclusive. Source confirmation, archive preflight, `--yes` and `--replace` use the management service. Browser installation and updates also need only the archive. After historical Release sidecars are removed, older Core versions need an upgrade for online installation and updates; see [release sequencing](../../../releasing.md).

See [management API usage](api.md#management-api) for endpoints and configuration reads/writes.

## Source builds

With `Build: true`, Core builds from source instead of downloading a Release asset, for example `POST /api/v1/packages/install` with `{"Source":"AlonaBot/alonabot-adapter-telegram","Build":true,"Ref":"v0.3.0","Confirm":true}`:

1. Core resolves `Ref` (branch, tag or commit; empty means the default branch) through `github_api_base`, downloads `https://github.com/<owner>/<repo>/archive/<commit>.tar.gz` using `github_download_prefix` when configured, and unpacks it under `<data_dir>/staging`. GitHub publishes no digest for source tarballs. When a prefix is used, the task log warns that the archive came through the prefix without digest verification. Use a trusted download mirror.
2. Core downloads the Go release Core itself was built with into `<data_dir>/toolchain/go` when missing, checking size and SHA-256 against the JSON listing of `go_download_base` (`?mode=json&include=all`, served by both `go.dev/dl/` and `golang.google.cn/dl/`).
3. The project is packed for Core's platform like `alonabot pack`: `CGO_ENABLED=0`, `GOTOOLCHAIN=auto`, modules come from `goproxy` and are verified by GOSUMDB (default `sum.golang.org`). `GOCACHE`, `GOMODCACHE`, `GOTMPDIR`, `TMPDIR` and `HOME` all live under `<data_dir>/cache`, so the scratch image can build. The Go subprocess inherits only `PATH`, `HTTP_PROXY`, `HTTPS_PROXY` and `NO_PROXY` from Core, with its Go settings set explicitly (`GOENV=off`, `GOWORK=off`).
4. The archive then goes through the usual install preflight, source trust and same-kind replacement confirmation, bound to source `github.com/<owner>/<repo>`. When `Ref` is a SemVer tag the version is the tag and must match `plugin.yaml`; any other commit gets the `plugin.yaml` version plus `+<12-character commit>`, for example `0.3.0+4769d92b0a8f`.

Updates use `POST /api/v1/packages/update` with `{"id":"…","confirm":true,"install":{"Build":true,"Ref":"…"}}`; without `Source` the bound source is built.

Builds run as background tasks: the request returns 202 with `{"task_id":"…"}` immediately. `GET /api/v1/tasks/{id}` returns `{"id","action":"install|update","status":"running|succeeded|failed","created_at","finished_at","log","result"}`; `log` holds each step and the complete standard error of the go command, and `result` preserves the operation's return value, including affected components and warnings on failure. On failure `http_status` and `error` match the synchronous error response, including 409 with `{"affected":[…]}` when confirmation is required; resubmit with `Confirm: true`, the build cache makes the rebuild faster. `GET /api/v1/tasks` lists tasks without `log`, and `DELETE /api/v1/tasks/{id}` cancels a running task or removes a finished record. Only one build runs at a time and queued tasks log that they are waiting. Tasks live only in memory, disappear when Core restarts, and task cancellation or Core shutdown terminates the managed Go command and its compiler descendants. The build lock and temporary directory are released after the process tree is empty.

`GET /api/v1/core/build-environment` returns `{"go_version":"go1.27.1","toolchain_bytes":0,"cache_bytes":0}`, with an empty `go_version` before the toolchain is downloaded. `DELETE /api/v1/core/build-environment?part=toolchain|cache` removes the toolchain or the cache, both when `part` is omitted, and returns the new usage; it returns 412 while a build runs. The toolchain takes about 250 MiB and the cache grows with builds.

Ordinary plugins that only depend on the AlonaBot SDK build lightly (a few hundred MiB and seconds in testing); components with large dependencies, such as the Agent with LLM SDKs, need about **2 GiB of available memory**, after accounting for Core and other workloads. Core compiles one package at a time and logs a warning when available memory is low on Linux; the build continues. On smaller hosts, install a Release or run `alonabot pack --target <os>/<arch>` on another machine and upload the archive for Core's platform.

If the task log warns that dependency downloads may be blocked, use System Settings to set `goproxy` to a reachable mirror such as `https://goproxy.cn,direct`, or set `proxy` to a network proxy and restart Core. `goproxy` changes apply to the next build. See [Go download and proxy settings](settings.md#core-settings-and-http-entry-point). The warning does not cancel the build.

Use `alonabot tune list` to inspect the startup tuning settings: `BUILD_MEMORY_SOFT_LIMIT` (768 MiB per Go process), `BUILD_GOGC` (50), `BUILD_MEMORY_WARN_BELOW` (1536 MiB, Linux only) and `BUILD_STALL_INTERVAL` (60s). These settings apply only to Core's managed toolchain.

Source builds support neither cgo nor private repositories and modules: Core sends no credentials to GitHub or module proxies and has no `GOPRIVATE`/`GONOSUMDB` settings. The image has no git, so the `direct` fallback in `goproxy` does not work inside the container and dependencies must be available through a proxy. The module must sit at the repository root and the source must not contain symbolic links. Windows hosts and Core binaries built with a development Go version do not support source builds yet.

## Export diagnostics
```fish
alonabot diagnose --data-dir ./data --since 24h -o diagnose.zip
```

Defaults collect 24 hours of logs, current settings/Active configuration, component/environment information, with redaction enabled. `--no-logs`, `--no-settings`, `--no-components` each omit a group; retain at least one. `-o` also accepts `--output`; otherwise create `alonabot-diagnostics-<UTC time>.zip` in the current directory.

Online export uses management API/Bearer token, automatically reading `<data_dir>/admin_token`, connecting to local listen and preserving base_url Host; `--admin-url` overrides the connection. Connection refusal triggers an offline attempt requiring unheld core.lock. Offline export reads the original directory without modifying it.

Without a usable Adapter instance schema, redact all leaf values in that instance configuration, preserving structure and full `${ENV_VAR}` expressions. `--no-redact` exports plaintext credentials. Logs may contain chat content; inspect the archive before attaching it to an issue.
