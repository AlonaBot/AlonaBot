# Unreleased

### Added

- Plugins can attach media to `llm.Generate`, `agent.Run` and their streaming variants. The SDK grants read access to the current `@agent`. Media processing requires a compatible Agent.
- Plugins can register `BeforeCompact` to contribute summary guidance and `AfterCompact` to observe published checkpoints. A compatible Agent dispatches these hooks.
