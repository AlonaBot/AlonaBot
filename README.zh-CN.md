[English](README.md) · 简体中文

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

<p align="center"><strong>轻量级、跨平台的 Go 聊天机器人框架。</strong><br>独立进程隔离运行，按需组合聊天平台、功能插件与 AI Agent，通过 WebUI 与 CLI 集中运维。</p>

<p align="center">
  <a href="https://alonabot.github.io/">文档</a> ·
  <a href="https://alonabot.github.io/docs/tutorial/project">插件开发</a> ·
  <a href="changelog/README.zh-CN.md">更新日志</a> ·
  <a href="CONTRIBUTING.zh-CN.md">参与贡献</a> ·
  <a href="https://github.com/AlonaBot/AlonaBot/wiki">Wiki</a> ·
  <a href="https://github.com/AlonaBot/AlonaBot/discussions">讨论区</a> ·
  <a href="https://github.com/AlonaBot/AlonaBot/issues/new/choose">报告问题</a> ·
  <a href="SECURITY.md">安全报告</a>
</p>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/sec-features-night.svg">
  <img src="docs/assets/sec-features-day.svg" alt="核心特性" width="100%">
</picture>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/features-zh-night.svg">
  <img src="docs/assets/features-zh-day.svg" alt="进程隔离、空闲休眠、模块解耦、Go SDK 与运维" width="100%">
</picture>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/sec-quickstart-night.svg">
  <img src="docs/assets/sec-quickstart-day.svg" alt="快速开始" width="100%">
</picture>

```sh
curl --fail --location -o docker-compose.yml https://raw.githubusercontent.com/AlonaBot/AlonaBot/main/docker-compose.yml
docker compose up -d
```

启动后访问 `http://127.0.0.1:7650` 进入 WebUI（默认预装 WebUI、Agent 与内置插件）。Linux / macOS 安装脚本、手动部署与插件开发请查看[安装文档](https://alonabot.github.io/docs/usage/install)与[快速上手](https://alonabot.github.io/docs/quick-start)。

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/sec-components-night.svg">
  <img src="docs/assets/sec-components-day.svg" alt="官方组件" width="100%">
</picture>

| 类型 | 仓库 | 说明与整合包状态 |
| --- | --- | --- |
| <picture><source media="(prefers-color-scheme: dark)" srcset="docs/assets/tag-console-night.svg"><img alt="WEBUI" src="docs/assets/tag-console-day.svg"></picture> | [alonabot-webui](https://github.com/AlonaBot/alonabot-webui) | 官方 Web 控制台：账号、权限、模型配置、商店安装与实时日志（预装并启用） |
| <picture><source media="(prefers-color-scheme: dark)" srcset="docs/assets/tag-agent-night.svg"><img alt="AGENT" src="docs/assets/tag-agent-day.svg"></picture> | [alonabot-agent](https://github.com/AlonaBot/alonabot-agent) | 官方 AI Agent：多模型、人格、记忆、MCP、Skills 与工具调用（预装，配置模型后可用） |
| <picture><source media="(prefers-color-scheme: dark)" srcset="docs/assets/tag-plugin-night.svg"><img alt="PLUGIN" src="docs/assets/tag-plugin-day.svg"></picture> | [alonabot-plugin-builtin](https://github.com/AlonaBot/alonabot-plugin-builtin) | 内置基础插件：帮助菜单、会话状态查询与常用管理命令（预装并启用） |
| <picture><source media="(prefers-color-scheme: dark)" srcset="docs/assets/tag-adapter-night.svg"><img alt="ADAPTER" src="docs/assets/tag-adapter-day.svg"></picture> | [alonabot-adapter-telegram](https://github.com/AlonaBot/alonabot-adapter-telegram) | Telegram Bot API 平台接入，支持私聊、群组、回调按钮与媒体收发（按需安装） |
| <picture><source media="(prefers-color-scheme: dark)" srcset="docs/assets/tag-adapter-night.svg"><img alt="ADAPTER" src="docs/assets/tag-adapter-day.svg"></picture> | [alonabot-adapter-onebot11](https://github.com/AlonaBot/alonabot-adapter-onebot11) | OneBot 11 协议接入，完整支持正反向 WebSocket、媒体与平台动作（按需安装） |
| <picture><source media="(prefers-color-scheme: dark)" srcset="docs/assets/tag-adapter-night.svg"><img alt="ADAPTER" src="docs/assets/tag-adapter-day.svg"></picture> | [alonabot-adapter-qq](https://github.com/AlonaBot/alonabot-adapter-qq) | QQ 官方机器人接入，支持群聊、私聊与频道消息事件（按需安装） |

预装组件由 [`internal/core/trust/preinstall.yaml`](internal/core/trust/preinstall.yaml) 集中登记，也可在 [plugin-store](https://github.com/AlonaBot/plugin-store) 发现或提交社区组件。

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/sec-docs-night.svg">
  <img src="docs/assets/sec-docs-day.svg" alt="文档与贡献" width="100%">
</picture>

| 你想做什么 | 从这里开始 |
| --- | --- |
| 安装、配置、升级或备份机器人 | [用户文档](https://alonabot.github.io/docs/usage/install) |
| 编写插件、Adapter 或 Agent | [插件开发指南](https://alonabot.github.io/docs/tutorial/project) |
| 了解 AlonaBot 的整体设计 | [设计导读](docs/agent/concepts/README.md) |
| 修改 Core、SDK 或 WebUI | [源码开发](docs/agent/development/README.md) · [架构地图](docs/agent/architecture/README.md) |
| 报告问题、提交修复或改善文档 | [贡献指南](CONTRIBUTING.zh-CN.md) |
| 查询管理 API 与协议行为 | [管理 API](docs/reference/management/api.md#管理-api) · [协议与会话](docs/reference/protocol/README.md#协议参考) |
| 构建与核对发行物 | [发行维护](docs/agent/releasing.md) |

欢迎修复问题、改善跨平台行为、补充文档和开发社区组件。提交问题时附上版本、系统和复现步骤，日志与配置先脱敏；较大的改动请先通过 Issue 讨论。

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/sec-license-night.svg">
  <img src="docs/assets/sec-license-day.svg" alt="许可证" width="100%">
</picture>

AlonaBot 与官方组件采用 [MIT License](LICENSE)。

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/footer-night.svg">
  <img src="docs/assets/footer-day.svg" alt="AlonaBot" width="100%">
</picture>
