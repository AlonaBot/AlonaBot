# AlonaBot glossary

This table is the single source for project domain terms: code names, comments and documents use these terms, one name per concept. Name a new concept in the relevant guide or protocol definition, add it here, then use it in code. Chinese version: [术语表](../../zh-CN/concepts/glossary.md).

| Term | Meaning |
| --- | --- |
| Core / Plugin | Host / component, normally a separate process; library mode shares the host |
| Adapter / Instance | Platform adapter / one configured platform account |
| Session | One authenticated connection between Core and a component |
| Generation | One committed combination of component program, configuration and data |
| Official component, preinstalled component | A component whose ID and repository source are listed in `official.yaml` / one of those also listed in `preinstall.yaml`, bundled with the release and installed and enabled on first start |
| Target / Actor | Send destination / event initiator; see sdk/message |
| Route / Handler / Hook | Registered route / callback / interception before or after events/sends |
| MessageChain / Segment | One logical send / its constituent segment |
| Message summary / 消息摘要 | Single-line log text describing one message or event, without media data |
| MediaRef / IncomingMedia / Grant | Uploaded media reference / inbound media description / read permission issued to another Session |
| Pending / Active | Configuration or generation awaiting activation / current generation |
| Budget / Deadline | Admission byte budget / absolute cutoff |
| Candidate | A generation not yet committed during a program update, explicit reload or configuration change that needs a restart: the copied managed database and the new Session started with it. It becomes Active when committed; a failure before commit discards it and resumes the old generation. See the [design guide](state-generations.md#state-generations-and-updates) |
| Journal | The identity, phase and resource references Core stores in `state.sqlite` for one candidate operation; preparation, cleanup and crash recovery work from it. See [`internal/core/journal`](../../../internal/core/journal) |
| Definition | Typed source of a platform feature: name, version and Go payload type; permission definitions are identified by name. |
| Declaration | Projection of a definition in an Adapter registration descriptor. |
| Implementation | An Adapter instance method handling a platform feature. |
| Registry | Binds definitions to instance methods and supplies registration, discovery and dispatch from a frozen Session snapshot. |
| Format Policy | Source and limit facts that determine format support. |
| Independent segment / attached segment | A segment that can be sent on its own / a quote or buttons that need content in the same chain. |
| Metadata | Display descriptions and examples. |
| Resource | A media, reference, button or message-chain node located by `x-alonabot-resource` in the definition Schema and processed by Core. |
| Projection | A declaration, Schema, codec or query result derived from a definition. |
| Receipt | Complete physical-operation results and input segment indexes, aggregated into one logical send status. |
