# Code organization and boundary checks

## Organize files by responsibility

- Establish semantic ownership before packages/files. Keep types/methods/validation/specific constants together; split large types by real inbound/outbound/storage operations.
- Group protocol payloads by complete subjects such as calls/registration/messages. Structures owning mutexes/channels/connections/lifecycle state belong to implementation.
- Avoid cross-domain dto.go/types.go/constants.go/utils.go; one type per file is unnecessary.
- Split by responsibility, considering navigation per operation, unique state ownership and ease of correct use, rather than line counts.

## Validate at boundaries

- Validate protocol/plugin/user/filesystem/external-platform inputs at trust boundaries. Internal calls trust types/preconditions without repeated nil checks or impossible-case fallbacks.
- Prefer concrete types, standard libraries and existing implementations. Small interfaces belong at real consuming boundaries, without per-implementation/test/hypothetical wrappers/options.
- Cancellable functions take context.Context first and propagate it. Every goroutine/connection/lock/temporary file needs an owner and exit path.
- Preserve chains with %w, logging only at the handling layer. Return partial results with errors instead of empty fabricated success.
- Limits/timeouts/retries/truncation/fallbacks require contractual or reproducible-failure evidence. Explain new dependencies/alternatives and obtain maintainer approval first.
- cmd/alonabot parses/assembles; protocol/database/process logic stays in responsible packages.
