# Unreleased

## Added

- Added `GET /api/v1/core/telemetry?window=5m|15m|30m` for real-time host summary, Core and component process-tree CPU%, RSS memory, uptime, role aggregates, and a 30-minute in-memory history ring; added `started_at` to `GET /api/v1/core`.
- Added Core lifecycle and atomic self-update endpoints (`GET /api/v1/core/lifecycle`, `POST /api/v1/core/lifecycle/restart`, `POST /api/v1/core/lifecycle/shutdown`, `GET /api/v1/core/update/status`, and `POST /api/v1/core/update/apply`) with environment guards, non-blocking 409 concurrency checks, SHA256 and `--version` preflight verification, `.bak` backup replacement, and cross-platform graceful restart. Windows self-update is disabled until interrupted updates can be recovered; upgrade the release archive on the host.
