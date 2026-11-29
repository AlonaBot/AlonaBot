# Unreleased

## Added

- Added `GET /api/v1/core/telemetry?window=5m|15m|30m` for real-time host summary, Core and component process-tree CPU%, RSS memory, uptime, role aggregates, and a 30-minute in-memory history ring; added `started_at` to `GET /api/v1/core`.

## Changed

- **SDK source API change**: renamed `sdk/bus` and the matching Core package to `pubsub`; split `sdk.Context` by command, event, rule, service, task, subscription, hook, and continuation. Update callback parameters and use `ContinuationContext` to wait for messages; see [migration examples](../../docs/development.md#choose-context-by-callback). Wire names and delivery semantics remain unchanged.
