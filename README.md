English · [简体中文](README.zh-CN.md)

<p align="center">
  <img src="docs/assets/mascot.png" alt="AlonaBot" width="200">
</p>

<h1 align="center">AlonaBot</h1>

<p align="center">
  <a href="https://github.com/AlonaBot/AlonaBot/actions/workflows/ci.yml"><img src="https://github.com/AlonaBot/AlonaBot/actions/workflows/ci.yml/badge.svg?branch=main" alt="Quality gate"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-MIT-blue?style=flat-square" alt="MIT"></a>
  <a href="go.mod"><img src="https://img.shields.io/badge/Go-1.27.1-00ADD8?style=flat-square&amp;logo=go&amp;logoColor=white" alt="Go 1.27.1"></a>
  <a href="https://github.com/AlonaBot/AlonaBot/releases/latest"><img src="https://img.shields.io/github/v/release/AlonaBot/AlonaBot?style=flat-square&amp;color=22B8CF" alt="Release"></a>
  <a href="https://hits.sh/github.com/AlonaBot/AlonaBot/"><img src="https://hits.sh/github.com/AlonaBot/AlonaBot.svg?style=flat-square&amp;label=Views&amp;color=22B8CF" alt="Views"></a>
  <a href="https://qm.qq.com/q/YD36YEiCqI"><img src="https://img.shields.io/badge/QQ-Group-12B7F5?style=flat-square&amp;logo=qq&amp;logoColor=white" alt="QQ Group"></a>
</p>

<p align="center">A lightweight, cross-platform chatbot framework in Go.<br>Install the components you need to build your bot.</p>

<p align="center">
  <a href="https://alonabot.github.io/en/">Documentation</a> ·
  <a href="https://alonabot.github.io/en/docs/tutorial/project">Plugin development</a> ·
  <a href="changelog/README.md">Changelog</a> ·
  <a href="CONTRIBUTING.md">Contributing</a> ·
  <a href="https://github.com/AlonaBot/AlonaBot/wiki">Wiki</a> ·
  <a href="https://github.com/AlonaBot/AlonaBot/discussions">Discussions</a> ·
  <a href="https://github.com/AlonaBot/AlonaBot/issues/new/choose">Report an issue</a> ·
  <a href="SECURITY.md">Security reports</a>
</p>

## Core features

- **Fault isolation**: With separate-process deployment, plugins, Adapters and Agents each run in their own process. A component crash leaves Core running; Core manages startup, shutdown and automatic restarts.
- **Decoupled modules**: Platform connectivity (Adapters), AI capabilities (Agents) and the management interface (WebUI) are separate from Core. You can replace official implementations with community or custom components at any time.
- **Low resource usage**: Disabled components do not start processes. Plugins that support hibernation exit when idle to release memory and wake automatically for messages, HTTP requests, scheduled tasks or calls from other components.
- **Plugin development**: Chainable command and event registration, hot reload, ready-to-use SQLite storage, configuration declarations rendered automatically as WebUI forms, i18n, and a test suite backed by a real Core.
- **Centralized operations**: Manage component updates, accounts and permissions, models, session settings and runtime logs through WebUI and CLI, with desktop and mobile support.

## Official components

| Component | Repository | Bundled deployment |
| --- | --- | --- |
| WebUI | [alonabot-webui](https://github.com/AlonaBot/alonabot-webui) | Preinstalled and enabled |
| Agent | [alonabot-agent](https://github.com/AlonaBot/alonabot-agent) | Preinstalled and enabled; usable after a model is configured |
| Built-in plugin | [alonabot-plugin-builtin](https://github.com/AlonaBot/alonabot-plugin-builtin) | Preinstalled and enabled |
| Telegram | [alonabot-adapter-telegram](https://github.com/AlonaBot/alonabot-adapter-telegram) | Install as needed |
| OneBot 11 | [alonabot-adapter-onebot11](https://github.com/AlonaBot/alonabot-adapter-onebot11) | Install as needed; currently supports receiving |
| QQ | [alonabot-adapter-qq](https://github.com/AlonaBot/alonabot-adapter-qq) | Install as needed |

Preinstalled components are listed in [`internal/core/trust/preinstall.yaml`](internal/core/trust/preinstall.yaml).

## Documentation and contributing

| What you want to do | Start here |
| --- | --- |
| Install, configure, upgrade or back up a bot | [User documentation](https://alonabot.github.io/en/docs/usage/install) |
| Write a plugin, Adapter or Agent | [Plugin guide](https://alonabot.github.io/en/docs/tutorial/project) |
| Understand how AlonaBot works | [Design guide](docs/en/concepts/README.md) |
| Change Core, SDK or WebUI | [Development](docs/en/development/README.md) · [Architecture](docs/zh-CN/architecture/README.md) |
| Report a problem, submit a fix or improve documentation | [Contributing](CONTRIBUTING.md) |
| Look up management APIs and protocol behavior | [Management API](docs/en/reference/management/api.md#management-api) · [Protocol and sessions](docs/en/development/protocol-behavior.md#protocol-and-session-behavior) |
| Build and verify release artifacts | [Release maintenance](docs/releasing.md) |

Contributions to fixes, platform support, documentation and community components are welcome. Include the version, operating system and reproduction steps when reporting a problem, and redact logs and configuration before sharing them. Discuss larger changes in an Issue first.

## License

AlonaBot and the official components use the [MIT License](LICENSE).
