# Events, messages and routing

**Only Core is trusted for identity**: an [`Event`](../../../contracts/proto/alonabot/v1/message.proto) describes a platform event, `Actor` is who triggered it, and `Target` identifies one conversation or topic under one Adapter instance ([`identity.proto`](../../../contracts/proto/alonabot/v1/identity.proto)). When an Adapter reports an event, Core rewrites its event ID, source and platform permissions. `Actor` comes only from trusted Adapter metadata and Core policy; identities claimed by plugins are never used. Admin status comes only from Core settings.

**How one message is processed** ([`internal/core/router`](../../../internal/core/router)):

1. The Adapter submits the event; Core checks instance ownership and inbound message-chain structure before persisting the receive cursor and rebuilding trusted fields.
2. The Router admits the event against count, byte and global budgets; when they are exhausted it returns queue full and the Adapter records a drop.
3. Session access is checked against the profile, and user/admin roles are computed.
4. PreEvent hooks may rewrite the business payload or stop dispatch; a multi-turn conversation waiting for the next message takes a matching message first.
5. Path commands are matched with the conversation's effective prefixes and arguments are bound. If no path command is recognized, regex, keyword, prefix, suffix and full-text matchers run before the Agent's message event routes. An Agent `STOP` ends dispatch; otherwise Raw handlers and the remaining message events follow.
6. A hibernating plugin is woken; after waking, Core re-checks generation, route and permission, issues media tokens for the receiver and calls the Handler.
7. When the Handler replies, the message service checks send policy, runs BeforeSend hooks, reserves AfterSend capacity and then calls the Adapter send once.
8. AfterSend hooks observe the result as a separate task and never delay the reply.

**Route kinds**: command, event, hook, service, schedule, HTTP and Bus subscription ([`route.proto`](../../../contracts/proto/alonabot/v1/route.proto)). A `STOP` from the command layer ends the whole dispatch chain; event routes run one by one and each Handler chooses to continue or stop propagation.

**Command consumption and propagation**: a recognized path command or a text matcher that passes its Rules sets `CommandConsumed`, which the Agent can check with `rule.NotCommand()`. Each stage sorts by `(priority, plugin_id, route_id)`. The Agent uses the ordinary event filtering and Rule flow and receives each message once. If it leaves the message unclaimed, Raw handlers and ordinary events continue. Other event types retain their dispatch order.

**Hook boundaries**: PreEvent may rewrite only the event payload, never identity; BeforeSend may rewrite only the message chain, which is then fully re-checked; AfterSend only observes. Outbound hooks cannot send messages, which prevents recursion.

**Cross-plugin collaboration**:

- **Service calls**: synchronous calls with results, forwarded by [`internal/core/broker`](../../../internal/core/broker) to the target plugin's current Session, waking it on demand. `InvocationContext` inherits `actor`, `default_target` and `chat_type` from the parent event; Service handlers read them through `ServiceContext` methods `c.User()`, `c.Session()` and `c.ChatType()`. Without a real inbound event, `chat_type` is `UNSPECIFIED`.
- **Publish/subscribe (`sdk/pubsub`)**: publishers use only their own namespace and Core returns as soon as it admits the event; no persistence, acknowledgement or redelivery, so offline subscribers miss it.

**Media**: media never travels inside ordinary calls. Uploads go in 1 MiB chunks and are checked against SHA-256 on commit, producing a `MediaRef` bound to its owner Session and consumer scope; grants can only stay equal or narrow ([`media.proto`](../../../contracts/proto/alonabot/v1/media.proto)).

**Why**: every path goes through Core, so permissions, limits and auditing live in one place. The protocol fixes what hooks can change, so plugins cannot forge each other's identity or send targets.
