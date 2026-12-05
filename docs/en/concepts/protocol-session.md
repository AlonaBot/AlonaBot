# Protocol and Sessions

The protocol is defined in [`contracts/proto/alonabot/v1`](../../../contracts/proto/alonabot/v1); Core and the SDK share the [`internal/wire`](../../../internal/wire) implementation.

The current protocol is **2.0**. Build Core and all components with matching SDK sources. Authenticated peers with an older major receive `FAILED_PRECONDITION: protocol major version mismatch`.

**Framing**: each frame is a 4-byte unsigned big-endian length followed by a Protobuf [`Envelope`](../../../contracts/proto/alonabot/v1/envelope.proto), with a 4 MiB limit on the Envelope payload, excluding the four-byte length prefix. The Envelope carries the frame kind, Session ID, call direction and call ID, deadline, trace ID, target, payload with its schema ID, and error information. A zero-length, oversized or undecodable frame fails the Session.

**Handshake**: a component becomes available in a fixed order:

1. `HELLO`: the component presents its identity and secret; both sides negotiate protocol version and capabilities.
2. `HELLO_ACK` with `Bootstrap`: Core sends private inputs such as the generation, candidate configuration, database descriptor, log level, phase and Session limits.
3. `REGISTER`: after configuration preparation and `OnStart`, the component submits all of its routes once; Core validates the whole set atomically.
4. `PREPARED`: Core confirms the persisted snapshot.
5. `ACTIVATE`: Core notifies the component after committing the single Active generation in its state database.
6. `ACTIVATED`: the component's `OnReady` succeeded; business calls begin.

**Calls**: calls match on `(Session, initiating side, call ID)` and carry absolute deadlines. A sub-call a plugin makes while handling a Core request attaches to that in-flight request with `parent_call_id`, inherits its trusted context, and can only keep or shorten its deadline. Cancellation is cooperative; side effects that already happened stay. Payload and error can both be present to report partial success, and callers keep both.

**Why**: registration is fixed once at startup while permissions and enablement are decided by Core at run time, so Core knows every component's declarations before dispatching. The same framing serves TCP, stdio and in-process mode, so the SDK does not care how it runs.
