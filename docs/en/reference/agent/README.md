# Agent, service and lifecycle API

This page defines the shared public contract for SDK consumers and Agent/Core implementers. Matcher builders, OnSleep and the existing text generation call have SDK implementations. Agent runs, hook scheduling, injections, rewriting and persistent Goals require Agent services. The Core runtime supports discovery, role authorization, reentry and streaming through four negotiated capabilities at version 1.

## In this directory

- [Matcher builders and sleep](matchers.md): Matcher builders, dispatch order and OnSleep
- [Generate and Run](generate-run.md): llm.Generate and agent.Run requests and modes
- [Eight Agent hook stages](hooks.md): The eight Agent hook stages
- [Generic service protocol](service-protocol.md): Service discovery, streaming and other generic Core interfaces
- [Persistent Goal management](goals.md): Persistent Goal management
- [Read inbound references](inbound-references.md): Reading the original message behind an inbound reference
- [Query and check outbound messages by target](outbound-messages.md): Querying and checking outbound messages by target
- [Named SDK values](named-values.md): Named enums for fixed-value SDK fields
