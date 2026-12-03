# AlonaBot design guide

[简体中文](../../zh-CN/concepts/README.md)

This guide is for developers reading the AlonaBot source for the first time. It walks through the current design in the order components → processes → protocol → messages → state → trust, and explains why each part works the way it does. The linked documents and source files are authoritative for details; update this guide when a core mechanism changes. An animated step-by-step walkthrough is on the documentation site's [architecture page](https://alonabot.github.io/en/docs/internals/architecture).

## In one sentence

Core is the only host and routing hub. Platform connectivity (Adapters), features (plugins), AI (Agents) and the management interface (WebUI) are installable, replaceable components that run in separate processes by default and talk only to Core, over one protocol.

## Components and roles

| Role | What it does | Official implementation | Processes |
| --- | --- | --- | --- |
| Core | Starts and stops components; identity and permissions, event dispatch, sending, media, configuration, scheduling, storage generations, management API | This repository | One |
| Adapter | Connects one platform's accounts to Core, reports events, performs sends and platform actions | Telegram, OneBot 11 | One per Adapter component, hosting all of its account instances |
| Plugin | Registers commands, events, hooks, services, scheduled tasks and HTTP routes | echo, showcase | One per plugin |
| Agent | Model providers, conversations and tool calls; runs like a plugin | alonabot-agent | One |
| WebUI | Static management interface assets, optionally with a backend process | alonabot-webui | None when static only |

Each component package declares its role, identity, version and source in `plugin.yaml`; Core parses it only through [`contracts/manifest`](../../../contracts/manifest). Component Go code depends only on the public SDK ([`sdk/`](../../../sdk)) and protocol packages, never on Core internals; allowed dependency edges are in the [architecture map](../../zh-CN/architecture/README.md).

**Why**: platforms, features and AI change at different speeds. As separate components they release and upgrade independently and can be swapped for community implementations; Core only has to keep the protocol stable.

## Further reading

| Topic | Read |
| --- | --- |
| Module responsibilities, allowed dependencies, state ownership | [Architecture map](../../zh-CN/architecture/README.md) |
| Protocol fields and message structures | [`contracts/proto/alonabot/v1`](../../../contracts/proto/alonabot/v1) |
| Build, generation, verification and CI | [Development](../development/README.md) |
| Management API, settings, hibernation and download mirrors | [Management reference](../reference/management/README.md) |
| Writing components with the SDK | [Component developer docs](https://alonabot.github.io/en/docs/tutorial/project), [Agent API](../reference/agent/README.md) |
| Coding and test rules | [Coding standards](../standards/README.md) |

## In this directory

- [Process model](process-model.md): Component processes, transports, hibernation and in-process mode
- [Protocol and Sessions](protocol-session.md): Protocol definitions, handshake and Sessions
- [Events, messages and routing](events-routing.md): Identity, events and messages, routing, service calls and pub/sub
- [State, generations and updates](state-generations.md): State ownership, generations and the candidate update flow
- [Trust boundaries](trust-boundary.md): Trust boundaries for plugins, plugin pages, platform users and management access
- [AlonaBot glossary](glossary.md): Single source for project domain terms
