# Unreleased

### Added

- Inbound references can carry original-message snapshots. SDK events and PreEvent retain content, source, and time; Core checks ownership and recursively authorizes media, while sends omit snapshots.
- Added `GET /api/v1/core/telemetry?window=5m|15m|30m` for real-time host summary, Core and component process-tree CPU%, RSS memory, uptime, role aggregates, and a 30-minute in-memory history ring; added `started_at` to `GET /api/v1/core`.

- Rich sends can require caller-input receipt indexes with `sdk.RequireOriginalSegmentIndexes()`. Core explicitly rejects any BeforeSend rewrite before platform side effects, for both interactive and scheduled sends.

- Plugins can query target-specific outbound formats, extension purposes/examples and combination rules, and run read-only checks through `sdk.DescribeMessage`, `sdk.CheckMessage` or their Context methods. Standard formats from older Adapters remain `unknown` while existing text limits stay available.
- Adapters can describe current behavior through `Descriptor.Formats`, `Descriptor.Combinations`, `Extension.Describe` and an optional `MessageChecker`. Checks preserve source kinds and use Core-authorized MIME metadata without fetching media or sending to the platform.
- `sdk/tool.ConfirmRequired` requires a trusted interactive user's confirmation even under an `allow` operation policy. `deny` takes precedence; existing `Confirm` and send entry points retain their policy semantics.

### Fixed

- Strict receipt checks compare Hook responses after completing reference targets, allowing equal SDK round trips while continuing to reject actual rewrites.

- Send receipts retain caller-input segment indexes after Core adds reply quotes, mentions, prefixes or a forward wrapper, preserving the correct parts for partial-delivery recovery.
- Outbound format queries use the instance's `message.reference` capability to update quote support.

## Changed

- **SDK source API change**: renamed `sdk/bus` and the matching Core package to `pubsub`; split `sdk.Context` by command, event, rule, service, task, subscription, hook, and continuation. Update callback parameters and use `ContinuationContext` to wait for messages; see [migration examples](../../docs/development.md#choose-context-by-callback). Wire names and delivery semantics remain unchanged.
- Support field-level hot/restart configuration application with independent revisions, idempotent operations, and reconciliation; preserve immediate Profile overrides and original generation rollback.
