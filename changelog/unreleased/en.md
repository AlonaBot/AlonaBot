# Unreleased

### Added

- Plugins can declare integer and floating-point ranges with `slider.range`, as well as `date`, `time` and `datetime` fields. Core validates bounds and date and time formats, and the SDK provides typed accessors for all five fields.
- Plugins can use `Visible()` or `Visible(check)` to show full tool definitions to the model up front, always or based on the current caller. `sdk/visible` provides checks for private chats, group chats, permissions and adapter IDs that plugins can combine with `Any` or `All`. `tool.List` reports the result in `Info.AlwaysVisible` for compatible Agents.
- The SDK adds `agent.GetContext`, which returns an `agent.Context` containing the persona, conversation history, archived messages, archive availability, and model details. It requires an Agent that provides `@agent/agent.context`.
- Plugins can start an automatically delivered conversation with `agent.RunTurn`, reconnect by ID, inspect results, subscribe to live events, cancel work or add input. When `BeforeRun` skips a turn with `RunPatch.Skip`, the Agent stays silent, omits the turn's messages from history and calls `AfterRun` with `RunOutcome.Skipped` set to `true`. These APIs require a compatible Agent.
- Plugins can attach media to `llm.Generate`, `agent.Run` and their streaming variants. The SDK grants read access to the current `@agent`. Media processing requires a compatible Agent.
- Plugins can register `BeforeCompact` to contribute summary guidance and `AfterCompact` to observe published checkpoints. A compatible Agent dispatches these hooks.
- Core can archive messages per profile. Archiving is off by default. Once enabled, all installed plugins can read the shared archive and per-chat write failure summaries through `sdk/history`. Plugins can request history from supported adapters and inspect coverage and completeness on `history.Page`. Administrators can clear archived content for the current chat.
- Path commands can register `AvailableWhen` to check live state when listed and again before execution. Automatic platform menus omit these commands, and the management API returns `dynamic_availability` for each command in the policy response.
- `llm.Request` adds `Fallback`. When a plugin sets `Model`, a compatible Agent calls only that model unless `Fallback` is true. An empty `Model` still uses the fallback chain. The field also applies to `agent.Run`.
- Unary RPC handlers can call `RPCContext.Continue` to return immediately and finish the work in a callback. The callback keeps the caller's trusted identity, so tool calls, authorization, confirmation and sends inside it behave as they would in the original call. Calls without a chat, such as those from scheduled tasks, can also continue, but the callback cannot reply to a default chat or `Wait`, and tools that need user permission or confirmation are refused. Services that deliver results asynchronously should agree with callers on who sends the final message.

### Changed

- Breaking: command routes lose `Args`, `Optional` and `RawTail`. Use struct tags and pointers for stable names, defaults, raw tails and optional arguments. Pass `c` directly and use `slog` in place of `c.Context()` and `c.Logger()`. Child goroutines inherit the call until the callback returns, then retain only component ownership.
- Breaking: replace `FromAdapters` with `rule.FromAdapterIDs` and `WithCapabilities` with instance methods and format policies. Use typed `Segment`, `Call` and `CallRaw` instead of `message.Extension` and `CallAction`.
- **Breaking SDK change**: `config.Values` is now `config.Config`. The SDK removed `config.Prepare`, `config.Loader` and `config.Prepared`. Read prepared configuration through `Config()`.
- **Breaking SDK change**: `*sdk.RPCContext` no longer provides messaging or platform action methods in unary or streaming RPC handlers. Return results to the caller so it can handle messages and platform actions. `AgentHook` and `AgentObserver` callbacks now take `*sdk.AgentHookContext`. Use the new read-only `c.AdapterID()`, available on every callback context with a trusted identity, to read the platform ID.
