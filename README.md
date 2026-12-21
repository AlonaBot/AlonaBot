English · [简体中文](README.zh-CN.md)

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/hero-night.svg">
  <img src="docs/assets/hero-day.svg" alt="AlonaBot" width="100%">
</picture>

<p align="center">
  <a href="https://github.com/AlonaBot/AlonaBot/actions/workflows/ci.yml"><img src="https://github.com/AlonaBot/AlonaBot/actions/workflows/ci.yml/badge.svg?branch=main" alt="Quality gate"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-MIT-129463?style=flat-square&amp;labelColor=1F2A44" alt="MIT"></a>
  <a href="go.mod"><img src="https://img.shields.io/badge/Go-1.27.1-00ADD8?style=flat-square&amp;logo=go&amp;logoColor=white&amp;labelColor=1F2A44" alt="Go 1.27.1"></a>
  <a href="https://github.com/AlonaBot/AlonaBot/releases/latest"><img src="https://img.shields.io/github/v/release/AlonaBot/AlonaBot?style=flat-square&amp;color=22B8CF&amp;labelColor=1F2A44" alt="Release"></a>
  <a href="https://hits.sh/github.com/AlonaBot/AlonaBot/"><img src="https://hits.sh/github.com/AlonaBot/AlonaBot.svg?style=flat-square&amp;label=Views&amp;color=18A7BE&amp;labelColor=1F2A44" alt="Views"></a>
  <a href="https://qm.qq.com/q/YD36YEiCqI"><img src="https://img.shields.io/badge/QQ-Group-0284C7?style=flat-square&amp;logo=qq&amp;logoColor=white&amp;labelColor=1F2A44" alt="QQ Group"></a>
</p>

<p align="center"><strong>A lightweight, cross-platform chatbot framework in Go.</strong><br>Run adapters, plugins and AI agents as isolated processes, managed centrally via WebUI and CLI.</p>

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

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/sec-features-night.svg">
  <img src="docs/assets/sec-features-day.svg" alt="Core features" width="100%">
</picture>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/features-en-night.svg">
  <img src="docs/assets/features-en-day.svg" alt="Process isolation, idle hibernation, modular runtime, Go SDK and console" width="100%">
</picture>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/sec-quickstart-night.svg">
  <img src="docs/assets/sec-quickstart-day.svg" alt="Quick start" width="100%">
</picture>

```sh
curl --fail --location -o docker-compose.yml https://raw.githubusercontent.com/AlonaBot/AlonaBot/main/docker-compose.yml
docker compose up -d
```

Open `http://127.0.0.1:7650` to access WebUI (WebUI, Agent and Built-in plugin come preinstalled). For Linux/macOS install scripts, manual setup or plugin development, see the [installation guide](https://alonabot.github.io/en/docs/usage/install) and [quick start](https://alonabot.github.io/en/docs/quick-start).

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/sec-components-night.svg">
  <img src="docs/assets/sec-components-day.svg" alt="Official components" width="100%">
</picture>

| Type | Repository | Capabilities & bundled status |
| --- | --- | --- |
| <picture><source media="(prefers-color-scheme: dark)" srcset="docs/assets/tag-console-night.svg"><img alt="WEBUI" src="docs/assets/tag-console-day.svg"></picture> | [alonabot-webui](https://github.com/AlonaBot/alonabot-webui) | Official Web console for accounts, permissions, models, store and logs (preinstalled) |
| <picture><source media="(prefers-color-scheme: dark)" srcset="docs/assets/tag-agent-night.svg"><img alt="AGENT" src="docs/assets/tag-agent-day.svg"></picture> | [alonabot-agent](https://github.com/AlonaBot/alonabot-agent) | Official AI Agent with multi-LLM, personas, memory, MCP, skills and tools (preinstalled; usable after configuring a model) |
| <picture><source media="(prefers-color-scheme: dark)" srcset="docs/assets/tag-plugin-night.svg"><img alt="PLUGIN" src="docs/assets/tag-plugin-day.svg"></picture> | [alonabot-plugin-builtin](https://github.com/AlonaBot/alonabot-plugin-builtin) | Built-in utility plugin for help menus, session inspection and admin commands (preinstalled) |
| <picture><source media="(prefers-color-scheme: dark)" srcset="docs/assets/tag-adapter-night.svg"><img alt="ADAPTER" src="docs/assets/tag-adapter-day.svg"></picture> | [alonabot-adapter-telegram](https://github.com/AlonaBot/alonabot-adapter-telegram) | Telegram Bot API adapter supporting DMs, groups, inline buttons and media (install on demand) |
| <picture><source media="(prefers-color-scheme: dark)" srcset="docs/assets/tag-adapter-night.svg"><img alt="ADAPTER" src="docs/assets/tag-adapter-day.svg"></picture> | [alonabot-adapter-onebot11](https://github.com/AlonaBot/alonabot-adapter-onebot11) | OneBot 11 adapter with forward/reverse WebSocket, media and platform actions (install on demand) |
| <picture><source media="(prefers-color-scheme: dark)" srcset="docs/assets/tag-adapter-night.svg"><img alt="ADAPTER" src="docs/assets/tag-adapter-day.svg"></picture> | [alonabot-adapter-qq](https://github.com/AlonaBot/alonabot-adapter-qq) | Official QQ bot adapter for groups, direct messages and channels (install on demand) |

Preinstalled components are listed in [`internal/core/trust/preinstall.yaml`](internal/core/trust/preinstall.yaml). Discover or submit community components in [plugin-store](https://github.com/AlonaBot/plugin-store).

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/sec-docs-night.svg">
  <img src="docs/assets/sec-docs-day.svg" alt="Documentation and contributing" width="100%">
</picture>

| What you want to do | Start here |
| --- | --- |
| Install, configure, upgrade or back up a bot | [User documentation](https://alonabot.github.io/en/docs/usage/install) |
| Write a plugin, Adapter or Agent | [Plugin guide](https://alonabot.github.io/en/docs/tutorial/project) |
| Understand how AlonaBot works | [Design guide](docs/agent/concepts/README.md) |
| Change Core, SDK or WebUI | [Development](docs/agent/development/README.md) · [Architecture](docs/agent/architecture/README.md) |
| Report a problem, submit a fix or improve documentation | [Contributing](CONTRIBUTING.md) |
| Look up management APIs and protocol behavior | [Management API](docs/reference/management/api.md#管理-api) · [Protocol and sessions](docs/reference/protocol/README.md#协议参考) |
| Build and verify release artifacts | [Release maintenance](docs/agent/releasing.md) |

Contributions to fixes, platform support, documentation and community components are welcome. Include the version, operating system and reproduction steps when reporting a problem, and redact logs and configuration before sharing them. Discuss larger changes in an Issue first.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/sec-license-night.svg">
  <img src="docs/assets/sec-license-day.svg" alt="License" width="100%">
</picture>

AlonaBot and the official components use the [MIT License](LICENSE).

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/footer-night.svg">
  <img src="docs/assets/footer-day.svg" alt="AlonaBot" width="100%">
</picture>
