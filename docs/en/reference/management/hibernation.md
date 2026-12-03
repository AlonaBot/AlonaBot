# Plugin hibernation

For plugin/agent components, omitted `sleep_capable` defaults to true; explicit false requires residency. Older builders wrote false when source omitted the field: rebuild those packages with the corrected builder; explicit false retains its meaning. Global `always_on`, development components, Adapters, WebUI, activity references and existing route rules still apply. HTTP, Hook, Raw, Bus subscriptions and continuous event routes return `route_requires_resident` under automatic policy. An explicit positive per-component duration overrides that route requirement with per-route warnings; manifest residency still applies.

Installed plugin/agent components resume their original generation from SUSPENDED for commands/events, Service and HTTP requests. Core's sole Waker delivers only after ACTIVATED, digest verification and complete binding, retaining admission's absolute deadline while waiting. Same-generation RESUME reuses configuration/DB, skips migrations, but still loads/fills/corrects/validates required configuration and requires results identical to the snapshot. Development components retain current bindings/lifecycle.

`internal/tune` registers `WAKE_QUEUE_REQUESTS=256` (≥1), `WAKE_QUEUE_BYTES=16MiB` (4MiB–`CORE_MAX_PAYLOAD`); queued payloads also consume Core's total budget. Override with `--args` using the same name/unit/range/source validation. HTTP waiting consumes count only; bodies stream after delivery. Wake failures map to 429 (budget full), 504 (deadline) or 503 (other). Idle defaults: `sleep.mode=always_on`, `sleep.idle_timeout=15m`, empty `sleep.plugins`. Overrides accept `never` or positive durations; removal restores automatic admission. `SLEEP_MIN_UPTIME=5m` (>0), `SLEEP_COLD_START_WINDOW=1h` (>0), `SLEEP_COLD_START_MAX=3` (≥1) are registered. Exceeding the cold-start cap keeps a plugin resident for one window, retaining the same cooldown deadline across starts. Scheduler expiry uses the same Waker/budgets, counting complete encoded HandlerRequest bytes. Static deadlines are original scheduled_at plus `JOB_TIMEOUT=15m` (>0); dynamic deadlines start on acquiring a concurrency slot, including cold start. Waiting retains its run slot and `TASK_CONCURRENCY=16` slot (≥1, ≤ SESSION_MAX_INFLIGHT).

The management CLI reads/changes per-plugin policy using `--data-dir`/`--admin-url`:
```fish
alonabot sleep-policy
alonabot sleep-policy my-plugin
alonabot sleep-policy my-plugin never
alonabot sleep-policy my-plugin 15m
alonabot sleep-policy my-plugin auto
```

No arguments returns global settings and every installed plugin/agent's policy/runtime; one ID returns that component. `auto` removes overrides; `never`/positive durations persist/apply immediately. `PUT /api/v1/core/sleep` changes global mode/timeout, both required. Management reads preserve hibernation. Policy queries needing routes without a valid committed snapshot return 412 / `FAILED_PRECONDITION`; global settings/runtime are independently readable. Resume failures after saving retain actual errors; GET again to verify saved settings.

See [architecture](../../../zh-CN/architecture/README.md) for wake/scheduler implementation/test entry points and [development](../../development/verification.md#verify-changes) for verification.

Deleting an Adapter instance clears its event cursor, Profile assignments and session access-list entries. Access modes and other instances’ entries are preserved. Reusing the instance name starts with a fresh cursor. Ordinary stops and restarts retain this state.
