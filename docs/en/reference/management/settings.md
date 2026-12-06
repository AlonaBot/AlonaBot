# Core settings and HTTP entry point

After acquiring core.lock, `run` reads `<data_dir>/core_config.json`; all Core settings come from this JSON object. A missing file is created with defaults and mode 0600. JSON syntax, duplicate keys and invalid roots report key paths/line/column with usage exit status. Unknown keys remain and are ignored; invalid types/values are corrected in the runtime copy with paths/reasons recorded.

Settings and defaults are defined in [`internal/core/settings`](../../../../internal/core/settings). `base_url` defaults to `http://127.0.0.1:7650`, shared by management and plugin routes. `admins`, `command_prefixes`, `reply`, `default_locale`, `log.sources` and `adapters` support parsing/saving. `command_prefixes_by_instance` is preserved as an unknown key and ignored until administrator prune removes it. For per-account prefixes, assign an instance's default profile and save prefix overrides through the platform API. The old `/api/v1/core/command-prefixes` route was removed. Local `run` assembles listen/logging/proxy/Base URL settings.

A complete string `${NAME}` expands its environment variable when read. NAME contains `A-Z`, `a-z`, digits/underscores, beginning with a letter/underscore. Missing variables make the value invalid; it falls back to its default and records a correction.

`(*settings.File).Update` edits the unexpanded document, validates it and replaces it via a mode-0600 temporary file, preserving other key order and `${...}` expressions, appending new keys at their object's end. Writeback uses two spaces and a trailing newline. Files have no format version: invalid JSON objects prevent startup; invalid values are corrected in memory without rewriting the file.

SDK runs `OnConfigLoad(ctx, raw)` before filling/correcting plugin values. `GET /api/v1/plugins/{id}/config` returns the active revision, `corrections`, and `unknown`. `POST /api/v1/plugins/{id}/config/prune` removes invalid Active keys into Pending; configuration apply activates them, or an explicit reload creates a new generation. Development components follow the same order: reload atomically updates their editable file, clears Pending after successful startup, and subsequent restart preserves cleanup.

Read Core corrections through `GET /api/v1/core/settings/corrections`; `POST /api/v1/core/settings/prune` writes cleanup. Adapter-instance GET also returns `corrections`/`unknown`; `POST /api/v1/adapters/{adapter_id}/instances/{instance_id}/prune` removes only that instance's invalid keys while preserving other values and `${...}` text. Correction/required validation runs per instance; failed instances keep editable settings while others start. See [management API](api.md#management-api) for application behavior.

Configuration preparation uses `internal/tune`'s `PHASE_CONFIG` (default 60s) for OnConfigLoad, filling/correction and required checks. `PHASE_MIGRATION` (default 15m) covers DB migrations; see [`internal/tune/params.go`](../../../../internal/tune/params.go).

In deployed runs, restart Core after manually editing settings. [Development runs](../../development/dev-run.md#development-runs-and-hot-reload) refresh settings/development instances on change, but startup-assembled settings such as listeners still require Core restart. Explicit CLI `--listen`, `--log-level`, `--log-format` override settings for that run only, leaving the file unchanged:
```fish
alonabot run --data-dir ./data --listen 127.0.0.1:8080
```

Use `alonabot logs --level critical` for serious faults only, or `alonabot run --log-level critical` to raise this run's global threshold. During runtime, `alonabot log-level global critical` saves the global threshold; `alonabot log-level <component ID> critical` sets a source. See [management API](api.md#management-api) for filtering and output settings.

Core exposes one public HTTP entry point at `listen` (default `127.0.0.1:7650`). Request Host hostname must match `base_url`: `/plugins/{id}/...` forwards to current Session routes, other paths go to management, other Hosts return 421. With defaults, lifecycle's private page is `http://127.0.0.1:7650/plugins/demo/page`. A nonloopback listener requires https `base_url` or nonempty `trusted_proxies` terminating TLS; both settings and `--listen` are validated.

All plugin-route responses, including Core errors, set `Content-Security-Policy: sandbox allow-scripts allow-forms allow-popups` and `X-Content-Type-Options: nosniff`, replacing plugin values. Core removes all plugin `Set-Cookie`/`Access-Control-Allow-Credentials` including trailers, logging only cookie names at WARN. Missing Content-Type becomes `application/octet-stream`. HTML uses this sandbox policy.

Adapters implement `adapter.HTTPRegistrar` and declare routes with `web.Register(routes, web.Route{…})` in `RegisterHTTP(routes web.Registrar)`. Core serves those routes under `/plugins/<Adapter package ID>/...` on the shared port, for example a OneBot 11 reverse WebSocket. Private routes need Core sessions; non-GET/HEAD Cookie requests need CSRF/Origin. Zero `Auth` requires Core session. Public `Auth: web.AuthPlatformToken` preserves incoming `Authorization` for Adapter platform-credential validation/platform error responses. Plugin routes always strip `Authorization`. Both strip incoming Cookie/CSRF/Forwarded/X-Forwarded-* and inject an internal proxy credential, constant-time checked/removed by SDK before user Handler. WebSocket Upgrade forwards bidirectionally without normal request deadlines; Core closes it on route withdrawal/Session invalidation.

A configured `proxy` becomes Core/child `HTTP_PROXY`/`HTTPS_PROXY`; otherwise existing `HTTP_PROXY`, `HTTPS_PROXY`, `NO_PROXY` pass through unchanged.

`go_download_base` (default `https://go.dev/dl/`, for example `https://golang.google.cn/dl/`) and `goproxy` (default `https://proxy.golang.org,direct`) are used only by [source builds](install.md#source-builds). `go_download_base` must be an HTTPS URL ending with `/`. Changes apply to subsequent downloads without restarting. `GET`/`PUT /api/v1/core/downloads` reads and writes both settings and the network `proxy`; changing `proxy` requires restarting Core. Configure GitHub API and archive addresses separately under [Component download mirrors](mirrors.md#component-download-mirrors).

First startup persists `<data_dir>/admin_token` with mode 0600 and prints only management address/file path. Local WebUI displays the pending token; copy/save it and click “I've saved it”. Remote browsers can read it explicitly:
```fish
alonabot admin-token show --data-dir ./data
```

`show` reads persisted credentials directly and works while Core runs. Normal login uses `POST /api/auth/login`, requiring controlled Origin and JSON token; success returns management Cookie/CSRF. Login/confirmation preserve the file.

Private plugin routes use valid management Cookie or Bearer token. Cookie-authenticated methods other than GET/HEAD also need `X-Alonabot-CSRF`/controlled Origin; failure returns 401. Public routes use plugin-declared callback source validation without management sessions. Before forwarding, Core strips management Cookie, Authorization and CSRF headers.

Before startup, run `alonabot admin-token init --data-dir ./data` if needed. For lost credentials explicitly use `admin-token reset`, invalidating old credentials/sessions and making the new generation pending confirmation. Both init/reset print file locations, require no TTY and require stopped Core.

With Core running and the current token, `POST /api/auth/token/rotate` rotates online. Response/persistent file update together, all old sessions revoke and the new generation awaits confirmation. CLI reads the updated file automatically.

Tuning parameters parse at startup; restart after changes. `default` prefixes/`reply` belong to `core_config.json`. Profile override collections use the fixed 4 MiB frame cap; `core.profile.*`/`sdk.profile.set_overrides` use ordinary RPC deadlines/Session budgets ([`internal/tune/params.go`](../../../../internal/tune/params.go)). List all parameters/effective values:
```fish
alonabot tune list
alonabot --args REQUEST_TIMEOUT=2s tune list
alonabot run --data-dir ./data --args REQUEST_TIMEOUT=2s --args ./tuning.txt
```

`--args` repeats before/after subcommands; later values override earlier ones. Inline arguments support comma-separated `KEY=VALUE`; files use one per line, ignoring blank lines and `#` comments. Durations use Go forms such as `2s`; sizes use `B`, `KiB`, `MiB`, `GiB`, rejecting decimal units such as `MB`. `run` logs final overrides/sources at WARN.

See `alonabot tune list` and [`internal/tune/params.go`](../../../../internal/tune/params.go) for `OPTIONS_PAGE` defaults/range. Chat-directory page caps are ten times the effective Core value; requested `limit` still defaults to 50.

## Container listener and first-run token claim

Ports publish only on host `127.0.0.1`. With `ALONABOT_CONTAINER=1`, the default listener is `0.0.0.0:7650`, while `base_url` remains `http://127.0.0.1:7650`; explicit `listen` wins. When this container exception applies, startup emits one WARN reminding you to publish only on host loopback. Remote management can use `ssh -N -L 7650:127.0.0.1:7650 user@host`, then the local address. For HTTPS reverse proxies configure `base_url`/`trusted_proxies` under [Core settings and HTTP](#core-settings-and-http-entry-point).

Keep the host port bound to `127.0.0.1` until you confirm the first-run token locally. Only then change the binding to `0.0.0.0` or another non-loopback address. With Docker's userland proxy, even LAN requests can appear to come from the gateway; anyone who reaches the published port before confirmation could claim the token and gain full management access.

The first-run endpoint `POST /api/auth/bootstrap` accepts direct local connections. With `ALONABOT_CONTAINER=1`, it also accepts the IPv4 default gateway from `/proc/net/route` for host requests routed through Docker's bridge. Host and Origin must still match the local `base_url`; requests with `Forwarded`, `X-Forwarded-*` or `X-Real-IP` are rejected. After confirmation, the endpoint stops returning the token.
