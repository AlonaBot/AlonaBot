# AlonaBot coding standards

[简体中文](../../zh-CN/standards/README.md)

Coding and test-submission rules for Core, SDK, protocol and example code. The [Simplified Chinese standards](../../zh-CN/standards/README.md) are the sole authoritative basis for PR review. See [contributing](../../../CONTRIBUTING.md) for the workflow and [architecture](../../zh-CN/architecture/README.md) for module boundaries.

## Style baseline

- Follow [Google Go Style Guide](https://google.github.io/styleguide/go/), including [Style Decisions](https://google.github.io/styleguide/go/decisions) and [Best Practices](https://google.github.io/styleguide/go/best-practices). Load go-google-style-guide/go-google-style-decisions/go-google-best-practices when available.
- Follow [package docs and comments](comments.md) and write comments in Simplified Chinese. Every named function and method, including private ones, needs an accurate responsibility comment. Anonymous callbacks need local explanations only as appropriate, without separate doc comments. Use step comments for meaningful multi-stage flows.
- Write for engineers with basic Go: clarity before brevity, no clever tricks or abstractions for hypothetical needs.
- Use the Go version in go.mod and gofmt.

## Apply and review

- New files follow all rules. Existing edits complete touched comments; repository-wide cleanup is separate from feature work.
- Tools check gofmt, [the comment check](../../../scripts/commentcheck/main.go), [golangci-lint](../../../.golangci.yml), build and generation; golangci-lint only blocks issues new relative to `origin/main`. The comment check covers step numbering and blank lines, function and method doc comments that define (`X 是……`), doc comments that start with `用于` and similar words, and exported doc comments that do not start with the identifier. The pre-commit hook runs the same checks; see [the development guide](../development/verification.md#verify-changes) to install it. Reviewers check names/comments/test scope using these rules; passing CI alone does not establish them.
- Comment-only edits need content/format/reference checks. Verify consumers when touching tool-readable go:generate/build tags.

## In this directory

- [Names and constants](naming.md): Domain terms, naming rules and named constants
- [Code organization and boundary checks](code-structure.md): Files by responsibility; validate only at trust boundaries
- [Logging and program output](logging-output.md): Default slog logger and English program output
- [Versioning and compatibility](compatibility.md): Versioning rules for state migrations and public APIs
- [Core state uses GORM](state-store.md): Core state access through GORM; DDL through go:embed
- [Package docs and comments](comments.md): Package docs, doc comments, step comments and spacing
- [Test submission rules](tests.md): Commit only integration tests and protocol number checks
