# Logging and program output

## Default logger and explicit dependencies

Core has one log output through standard log/slog; fields/formats/levels follow internal/core/logging.

- Write each log message as a readable sentence, including DEBUG records. Name the component or route, describe the action and result, and include the reason for a failure or state change. Keep structured attributes for filtering and Trace correlation; the message must make sense on its own. For example, use `Component rollpig changed from ACTIVE to QUIESCING: idle timeout` instead of a generic state-change title followed by fields. Keep message bodies, credentials and other protected values out of summaries.
- Immediately after logging.Open, cmd/alonabot calls slog.SetDefault(out.Logger()) before constructing Core. internal/core packages call slog.Info/Warn/Error/With at logging sites, without storing slog.Default/With results in constructors/fields/package variables.
- Add no logging constructor parameters/Options/fields/context values. Component processes use SDK's default logger.
- Keep these dependencies explicit:
  - Stateful data_dir-specific *state.Store/*adapter.Registry/*router.Router/*policy.Policy and package Limits: state/limits belong to the assembled Core instance.
  - *wire.Budget: Core/SDK share internal/wire, plugin side nil. Explicit arguments distinguish budgets even within library mode.
  - Clocks advanced by tests (now/Options.Now) control the same tested instance's time.
  - supervisor.Spec.Log receives one process's output, preserving source/Session and a separate callback.
- To capture Core logs, set slog.SetDefault to the capture Handler before constructing objects, restore through t.Cleanup and avoid t.Parallel.

<a id="pre-release-compatibility"></a>

## Program output uses English

- Logs/errors/CLI/panics/test failures/protocol safe_message use English. Error strings start lowercase without periods; %w context states the operation, e.g. open SQLite: %w.
- End-user UI/bot text uses i18n dictionaries with English source and Simplified Chinese translations.
- Code comments and repository maintenance guides use Simplified Chinese, with the Chinese maintenance documents as the authoritative source. Keep both root README entry points; the documentation site provides installation, usage and component development guides in English and Simplified Chinese.
