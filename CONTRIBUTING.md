# Contributing to AlonaBot

[简体中文](CONTRIBUTING.zh-CN.md)

Contribute fixes, documentation, platform support and community components. This guide covers the process from reporting an issue to submitting a PR. See [development](docs/agent/development/README.md) for tools and commands and [coding standards](docs/agent/standards/README.md) for coding and test rules.

Submit component changes to the corresponding [official repository](README.md#official-components). This repository maintains Core, SDK, protocols, examples and bundled releases.

## Start with a concrete problem

Use [Discussions](https://github.com/AlonaBot/AlonaBot/discussions) for usage questions and design discussions. Report vulnerabilities privately following the [security policy](SECURITY.md). The [Wiki](https://github.com/AlonaBot/AlonaBot/wiki) provides task navigation.

Search existing Issues and open or merged PRs, and check current source. If a fix already exists, help reproduce or review it. For larger features, protocol changes or data changes, open an Issue describing the problem, expected behavior and approach, and wait for maintainer agreement.

- **Bugs**: provide version, operating system and architecture, reproduction steps, expected and actual results, and complete errors. Reduce the issue to a repeatable example where possible.
- **Features**: describe the actual use case, missing capability and expected result. Prefer separate components for platform integrations.
- **Documentation**: identify the step that caused difficulty and its command or behavior. Small corrections can go directly into a PR.

Before sharing logs, configuration or diagnostics, redact Bot Tokens, management tokens, database credentials and real user data. Report suspected credential leaks or security vulnerabilities privately following the [security policy](SECURITY.md). Avoid publishing exploitable details in public Issues.

## Prepare the environment

Follow [environment setup](docs/agent/development/environment.md#准备环境). Go changes usually need only Go. Protocol generation also needs protoc; WebUI changes need Node and npm.

Create a focused branch from the latest main. Fork contributors should first synchronize upstream main. Suggested names include `fix/problem`, `feat/feature` and `docs/topic`.

Each PR should address one coherent problem. Keep unrelated refactoring, personal settings and temporary acceptance artifacts out of it. Worktrees support parallel independent tasks.

## Keep changes in sync

- Update generator sources and regenerate their outputs.
- Update affected callers, examples and guides with behavior changes. For database, process lifecycle and public protocol changes, describe failure handling and recovery.
- Public dependency scope and linking costs are documented in [dependency management](docs/agent/development/dependency-approval.md#依赖管理).

## Install commit hooks

After installing Go, pre-commit and golangci-lint, run this in the repository root:

```sh
git config --local core.hooksPath scripts/hooks
```

This setting applies only to this repository (including its linked worktrees) and overrides a global hooksPath. The repository hooks run staged-file checks and commit-msg validation through pre-commit.

To validate a message file manually, run `pre-commit run commitcheck --hook-stage commit-msg --commit-msg-filename <file-path>`.

## Submit a PR

Commit messages, PR titles and squash merge messages follow Conventional Commits.

1. Use `type(scope): 中文摘要`, for example `fix(scheduler): 修复休眠唤醒后的任务交付`.
   - Types are `feat`, `fix`, `docs`, `refactor`, `test`, `ci`, `build`, `chore`, `perf`, `revert` and `style`.
   - Use the actual module name as a nonempty scope of lowercase English letters and digits, optionally joined by hyphens. Reviewers check that the scope matches the changes.
   - Describe the technical change in Simplified Chinese, explain the reason in the body when needed, and omit task numbers, model names and tool attribution.
2. Use `type(scope)!: 中文摘要` for breaking changes, and include a separate line such as `BREAKING CHANGE: 具体影响及迁移方式` describing the impact and migration in the commit, PR and squash merge bodies.
3. Target main and complete the [PR template](.github/PULL_REQUEST_TEMPLATE.md): reason, verification, compatibility, risks and checklist. Link an Issue with `Closes #number`.
4. Review the diff for scope and necessary adjacent changes. Exclude credentials, personal task records, runtime data and temporary tests.
5. Wait for checks on the current head and maintainer review. Make requested corrections and run affected verification.

After confirming scope, implementation, verification and deferred items, the maintainer writes the final squash title and body to a message file and runs `go run ./scripts/commitcheck <file-path>`. Once validation passes, squash-merge using that message and verify the resulting commit on main.

Contributors deliver through PRs; maintainers control official versions, signatures and releases.

## CI and review

- [Quality gate](.github/workflows/ci.yml) checks whitespace and allowed main paths.
  - PRs with Go, protocol or CI execution changes (excluding PR metadata) run formatting, generation consistency, vet, affected-package ordinary tests and a Go build; changes under `tests/` run that module's ordinary tests.
  - Only manual runs and releases run race tests, cross-component integration tests, five-target pure-Go builds and release-tool checks in parallel.
  - Authors verify frontend changes following the development guide.
- [PR metadata](.github/workflows/pr-metadata.yml) checks the title, breaking change description, required sections and checklist of open non-draft PRs in a trusted base checkout.
  - It also fetches the PR head Git objects and validates each new commit relative to base with `go run ./scripts/commitcheck --range "$BASE_SHA" "$HEAD_SHA"`. Maintainers review the actual contents.
- GitHub automation handles path labels, assignment and review requests. Metadata workflows keep code separate from secrets.
- main contains the product, current conventions and public engineering documentation. CI rejects personal Agent configuration, coordination records and historical implementation or acceptance artifacts.

Maintainers manage branch protection; workflows define actual CI commands and permissions.

## Contribution license

AlonaBot and official components use the [MIT License](LICENSE). Ensure you can contribute your code and documentation under this license. Preserve third-party copyright and license notices.

## Coding standards

See [coding standards](docs/agent/standards/README.md) for Go style, naming, comments, logging, compatibility and test-submission rules.
