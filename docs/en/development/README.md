# Source development

[简体中文](../../zh-CN/development/README.md)

Run a plugin from source, then work in Core, SDK, Adapter, Agent or WebUI as needed. See [contributing](../../../CONTRIBUTING.md) for workflow and [architecture](../../zh-CN/architecture/README.md) for modules/data ownership. This guide maintains environments, commands and verification; management endpoints and runtime behavior are in the [management reference](../reference/management/README.md); installing and running a bot is in the [user documentation](https://alonabot.github.io/en/docs/usage/install).

## Agent, streaming services and lifecycle API

[Complete parameters, capability status, eight hook stages and Goal recovery](../reference/agent/README.md).

## In this directory

- [Environment and CLI version](environment.md): Toolchain setup and CLI version queries
- [Dependency management](dependencies.md): Locked versions and approved uses of direct dependencies
- [Official component development](official-components.md): Developing and testing official component repositories
- [Code generation](codegen.md): Regenerating Protobuf, generator and changelog outputs
- [Verify changes](verification.md): Pre-commit hook and checks for each kind of change
- [GitHub Actions](github-actions.md): CI workflows and their checks
- [Development runs and hot reload](dev-run.md): Building, development runs and hot reload
- [Choose Context by callback](contexts.md): Context types and operations available in each callback
- [Protocol and session behavior](protocol-behavior.md): Protocol version, frames, session and call behavior
- [Configuration changes while running](config-changes.md): Hot-reload configuration and OnConfigChanged
