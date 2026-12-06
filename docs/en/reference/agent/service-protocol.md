# Generic service protocol

Declare a unary method with `rpc.JSON[In, Out](target)` or `rpc.Proto[In, Out](target)`. Register it with `rpc.Register(owner, method).Handle(handler)` and invoke it with `method.Call(ctx, in)`. Pass the handler's `*sdk.RPCContext` or its `Context()` to inherit the parent call. The binding expires when the handler returns. Unary and streaming calls can return a valid result alongside a business error.

```go
descriptors, err := rpc.Discover(ctx, rpc.Filter{InputSchemaID: inputID})
rpc.RegisterStream(owner, rpc.StreamJSON[In, Delta, Out]("/service_name")).Handle(
    func(c *sdk.RPCContext, in In, emit func(Delta) error) (Out, error) { /* ... */ })
stream := rpc.StreamJSON[In, Delta, Out]("plugin_id/service_name")
result, err := stream.Call(ctx, in, onDelta)
```

Service declarations on the provider may use `/service_name` to bind the authenticated plugin identity. Builder.Reentrant() explicitly allows callback reentry; Builder.Priority(int32) controls order. Access and Permission retain their meanings. Ordinary services retain cycle rejection. Reentrant calls still check the direct caller, permission, depth, deadline and valid Session. The `@agent` allowlist alias resolves to the currently installed Agent identity. `c.Reentrant()` on `*sdk.RPCContext` returns true when the invocation's ancestor plugin chain already contains the receiving plugin's own ID.

`Builder.Optional()` declares that callers may skip the service after a call-level error; services default to required. `Descriptor.Optional` returns this declaration. Core stores and returns the flag; the caller applies its error policy.

Service calls inherit the parent event's `actor`, `default_target` and `chat_type` through `InvocationContext` (`chat_type = 8`). Use `c.User()`, `c.Session()` and `c.ChatType()` in a Service handler. Without a real inbound event, `c.ChatType()` returns `message.ChatUnspecified`.

Filter has InputSchemaID string, InputSchemaVersion uint32, OutputSchemaID string and OutputSchemaVersion uint32; empty IDs and zero versions independently mean unrestricted. Discovery returns only effective services accessible to the current caller, including valid snapshots that can be woken on demand. Disabled and uninstalled plugins are excluded, and discovery does not wake plugins. Results are ordered by `(priority, plugin_id, route_id)`. Descriptor contains Target, PluginID, RouteID, Priority, Encoding, InputSchemaID/Version, OutputSchemaID/Version, DeltaSchemaID/Version, Reentrant and Optional. Empty delta Schema means an ordinary service. Agent recognizes hook stages through their shared input/output Schema identities.

JSON Schema identities are the full package import path plus `.` plus the named type. The version defaults to 1 and a type can override it with `SchemaVersion() uint32`. The generator follows `rpc.JSON` and `rpc.StreamJSON` through wrappers. `rpc.Proto` uses message descriptors and version 1. JSON supports `json.RawMessage` as a raw value and `time.Time` as an RFC3339 date-time string. Tool inputs additionally require a JSON object.

The four capability names are `service_discover`, `service_role_access`, `service_reentrant` and `service_stream`, each at version 1. Core and SDK advertise them through the existing HELLO/HELLO_ACK supported/required/intersection negotiation. The Core runtime checks discovery and streaming requests against the authenticated caller Session's actual intersection. Calls lacking discovery or streaming capability return Unsupported. Plugins declaring role authorization, reentry or streaming fail activation explicitly with Unsupported when the capability is absent. Ordinary Agent/Goal calls preserve lookup errors: missing services return NotFound; an unavailable Agent role preserves the existing Unavailable error.

The transport uses existing bidirectional REQUEST/RESPONSE frames. `core.service.discover` uses ServiceDiscoverRequest/Response. `core.service.stream.call` uses ServiceStreamCallRequest; the initial call stays in flight and the final RESPONSE carries the declared business result and optional error. Providers send ServiceStreamDeltaRequest to `core.service.stream.emit` under their trusted parent. Core assigns the provider stream ID and binds it to the receiver SDK's correlation ID, the authenticated Session and the in-flight parent, then forwards deltas to `sdk.service.stream.delta`. Receiver processing completes before its ACK, so emit supplies backpressure. Sequence starts at zero and increments per successful acknowledgement. Forged IDs, out-of-order sequences and emits after completion return specific errors. Cancellation, deadlines, disconnects, frame limits and in-flight budgets follow the original call chain.

When `onDelta` fails, the SDK cancels the stream and returns the callback error alongside any remote error it received.

Protocol sources: [service.proto](../../../../contracts/proto/alonabot/v1/service.proto), [route.proto](../../../../contracts/proto/alonabot/v1/route.proto), [invocation.proto](../../../../contracts/proto/alonabot/v1/invocation.proto). ServiceSpec uses reentrant=7, delta_schema_id=8, delta_schema_version=9 and optional=10 (bool). Ordering uses the existing RouteDescriptor.priority. ServiceInvocation.stream_id=7 binds the trusted in-flight call. StreamCall fields target/stream_id/encoding/schema_id/schema_version/payload are numbered 1–6; StreamDelta fields stream_id/sequence/encoding/schema_id/schema_version/payload are numbered 1–6. Core validates Session, parent, identity, access, deadline and sequence. The stream ID correlates calls; Session and parent supply authentication.
