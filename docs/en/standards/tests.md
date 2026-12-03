# Test submission rules

Commit only **integration tests** and **protocol-number checks**. Other tests stay local. Committed tests impose lasting maintenance costs and should guard main paths/cross-process/component failures rather than coverage breadth.

- **Integration tests** drive this repository's real implementations through public entry points: Core, SDK Sessions, SQLite, filesystems and OS locks. Reuse repository examples or minimal protocol peers to verify host contracts; peers declare only the capability under test without reproducing application business logic.
- **Dependency direction**: tests, fixtures, overlays, CI and release verification follow the [architecture map](../../zh-CN/architecture/dependencies.md#依赖方向). Application business tests belong in their own repositories.
- **Protocol-number checks** are limited to contracts/wirespec_test.go, protecting field/enum numbers.
- **SDK-bound tests stay local**: sdk/ has no committed tests; internal/core/supervisor retains only SDK-independent supervisor_test.go. Add no testdata plugins. Use *_local_test.go and record results in PR.
- **Count**: default one main-path integration test per PR, covering required behavior/cross-process failures. Explain multiple tests in PR. Use local checks for other cases; record inputs/commands/platform/results per [development](../development/verification.md#verify-changes).
- Unit/boundary/regression/temporary tests use ignored *_local_test.go within packages. One-off scripts outside packages go in tmp/test/.
- **Frontend**: Core CI does not run frontend tests, so committed frontend tests provide no gate. Pure Schema/patch/API-format checks use ignored .local.test.ts/.local.test.tsx, matched by vitest. npm run test uses vitest run --passWithNoTests, allowing checkouts without local tests.
- Integration tests map to required behavior or V identifiers. Table-drive equivalent cases; avoid getter/constructor/obvious-branch tests.
- PRs state added committed test lines, other local checks and results. Local tests remain uncommitted, with reproducible conclusions.
