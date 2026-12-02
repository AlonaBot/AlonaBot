# Unreleased

### Added

- Inbound references can carry original-message snapshots. SDK events and PreEvent retain content, source, and time; Core checks ownership and recursively authorizes media, while sends omit snapshots ([#351](https://github.com/AlonaBot/AlonaBot/pull/351)).
- Added `GET /api/v1/core/telemetry?window=5m|15m|30m` for real-time host summary, Core and component process-tree CPU%, RSS memory, uptime, role aggregates, and a 30-minute in-memory history ring; added `started_at` to `GET /api/v1/core` ([#350](https://github.com/AlonaBot/AlonaBot/pull/350)).
- Added Core lifecycle and atomic self-update endpoints (`GET /api/v1/core/lifecycle`, `POST /api/v1/core/lifecycle/restart`, `POST /api/v1/core/lifecycle/shutdown`, `GET /api/v1/core/update/status`, and `POST /api/v1/core/update/apply`) with environment guards, non-blocking 409 concurrency checks, SHA256 and `--version` preflight verification, `.bak` backup replacement, and cross-platform graceful restart. Windows self-update is disabled until interrupted updates can be recovered; upgrade the release archive on the host ([#352](https://github.com/AlonaBot/AlonaBot/pull/352)).
- Rich sends can require caller-input receipt indexes with `sdk.RequireOriginalSegmentIndexes()`. Core explicitly rejects any BeforeSend rewrite before platform side effects, for both interactive and scheduled sends ([#351](https://github.com/AlonaBot/AlonaBot/pull/351)).
- Plugins can query target-specific outbound formats, extension purposes/examples and combination rules, and run read-only checks through `sdk.DescribeMessage`, `sdk.CheckMessage` or their Context methods. Standard formats from older Adapters remain `unknown` while existing text limits stay available ([#351](https://github.com/AlonaBot/AlonaBot/pull/351)).
- Adapters can describe current behavior through `Descriptor.Formats`, `Descriptor.Combinations`, `Extension.Describe` and an optional `MessageChecker`. Checks preserve source kinds and use Core-authorized MIME metadata without fetching media or sending to the platform ([#351](https://github.com/AlonaBot/AlonaBot/pull/351)).
- `sdk/tool.ConfirmRequired` requires a trusted interactive user's confirmation even under an `allow` operation policy. `deny` takes precedence; existing `Confirm` and send entry points retain their policy semantics ([#351](https://github.com/AlonaBot/AlonaBot/pull/351)).

### Fixed

- Agent message events run before Raw handlers, preventing catch-all listeners from consuming mentions, private chats, or wake-word messages first. Path commands and all five text matchers retain precedence; an Agent stop skips later Raw handlers and message events.
- Core validates ordinary inbound message chains before advancing the receive cursor and rechecks PreEvent rewrites, keeping malformed entity ranges out of plugins ([#355](https://github.com/AlonaBot/AlonaBot/pull/355)).
- When a partial platform send and reply-decoration storage both fail, callers receive both error reasons and existing receipts, preserving the platform error code and trace ([#355](https://github.com/AlonaBot/AlonaBot/pull/355)).
- Cancelling a source build or stopping Core reclaims the managed Go command and its compiler descendants before releasing the build lock and temporary directory ([#355](https://github.com/AlonaBot/AlonaBot/pull/355)).
- Failed asynchronous installs and updates retain affected components and warnings; `command.Get` returns valid menu entries alongside the original error ([#355](https://github.com/AlonaBot/AlonaBot/pull/355)).
- Nil AI Hook observers report `handler is nil` during registration, preventing a nil-function panic at execution time ([#355](https://github.com/AlonaBot/AlonaBot/pull/355)).
- `plugintest.Connect` records the Adapter from the actual send session, keeping cross-platform sends consistent with their instance and account ([#355](https://github.com/AlonaBot/AlonaBot/pull/355)).
- Management and recovery scenarios can build the current fixture packages and Core again. Scenario or CI script changes build the fixtures, and official-source-only changes run initialization checks ([#355](https://github.com/AlonaBot/AlonaBot/pull/355)).
- Strict receipt checks compare Hook responses after completing reference targets, allowing equal SDK round trips while continuing to reject actual rewrites ([#351](https://github.com/AlonaBot/AlonaBot/pull/351)).
- Send receipts retain caller-input segment indexes after Core adds reply quotes, mentions, prefixes or a forward wrapper, preserving the correct parts for partial-delivery recovery ([#351](https://github.com/AlonaBot/AlonaBot/pull/351)).
- Outbound format queries use the instance's `message.reference` capability to update quote support ([#351](https://github.com/AlonaBot/AlonaBot/pull/351)).

### Changed

- **SDK source API change**: renamed `sdk/bus` and the matching Core package to `pubsub`; split `sdk.Context` by command, event, rule, service, task, subscription, hook, and continuation. Update callback parameters and use `ContinuationContext` to wait for messages; see [migration examples](../../docs/development.md#choose-context-by-callback). Wire names and delivery semantics remain unchanged ([#354](https://github.com/AlonaBot/AlonaBot/pull/354)).
- Support field-level hot/restart configuration application with independent revisions, idempotent operations, and reconciliation; preserve immediate Profile overrides and original generation rollback ([#358](https://github.com/AlonaBot/AlonaBot/pull/358)).
- **Library-mode API change**: the library-mode entry moved from the module root package `github.com/AlonaBot/AlonaBot` to `github.com/AlonaBot/AlonaBot/embedded`; functions, options and behavior are unchanged. Host programs change the import to `github.com/AlonaBot/AlonaBot/embedded` and replace references such as `alonabot.Run`, `alonabot.Start`, `alonabot.Plugin`, `alonabot.DataDir` and `*alonabot.Core` with the `embedded.` prefix. `alonabot build` now detects library applications by a main package importing that package. `plugintest` usage is unchanged ([#376](https://github.com/AlonaBot/AlonaBot/pull/376)).
