package sdk

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	internaldecl "github.com/AlonaBot/AlonaBot/sdk/internal/declaration"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	permissionapi "github.com/AlonaBot/AlonaBot/sdk/permission"
	"github.com/AlonaBot/AlonaBot/sdk/rpc"
)

// RPCStream starts registering a JSON service that emits acknowledged deltas.
//
// Wait for the caller to acknowledge a progress update before returning the final result.
//
//	p.RPCStream(rpc.StreamJSON[ExportRequest, ExportProgress, ExportResult]("/export")).
//		Access(rpc.AccessPrivate).Handle(func(c *sdk.RPCContext, req ExportRequest, emit func(ExportProgress) error) (ExportResult, error) {
//			if err := emit(ExportProgress{Stage: "started"}); err != nil {
//				return ExportResult{}, err
//			}
//			return exportReport(c, req)
//		})
//
// Expose an optional stream to one other plugin.
//
//	p.RPCStream(rpc.StreamJSON[ExportRequest, ExportProgress, ExportResult]("/preview")).
//		Access(rpc.AccessAllowlist, "reports-ui").Optional().
//			Handle(func(c *sdk.RPCContext, req ExportRequest, emit func(ExportProgress) error) (ExportResult, error) {
//				return ExportResult{}, emit(ExportProgress{Stage: "finished"})
//			})
//
// See [Streaming RPC].
//
// [Streaming RPC]: https://alonabot.github.io/en/docs/advanced/services#streaming-rpc-and-discovery
func (p *Plugin) RPCStream[In, Delta, Out any](declaration rpc.Stream[In, Delta, Out]) *streamBuilder[In, Delta, Out] {
	return registerStream[In, Delta, Out](&p.scope, declaration)
}

// RPCStream starts registering a JSON service that emits acknowledged deltas.
//
//	stream := rpc.StreamJSON[ExportRequest, ExportProgress, ExportResult]("/export")
//	sub.RPCStream(stream).Handle(func(c *sdk.RPCContext, req ExportRequest, emit func(ExportProgress) error) (ExportResult, error) {
//		return ExportResult{}, emit(ExportProgress{Stage: "finished"})
//	})
//
// See [Plugin.RPCStream] for more examples.
func (s *SubPlugin) RPCStream[In, Delta, Out any](declaration rpc.Stream[In, Delta, Out]) *streamBuilder[In, Delta, Out] {
	return registerStream[In, Delta, Out](&s.scope, declaration)
}

// streamHandler waits for the recipient to acknowledge each emitted delta.
type streamHandler[In, Delta, Out any] = func(*RPCContext, In, func(Delta) error) (Out, error)

// registerStream adds a stream in the same namespace and order as unary RPCs.
func registerStream[In, Delta, Out any](scope *pluginScope, declaration rpc.Stream[In, Delta, Out]) *streamBuilder[In, Delta, Out] {
	target := internaldecl.Stream[In, Delta, Out](declaration).Target()
	return &streamBuilder[In, Delta, Out]{builder: registerRPC(scope, rpc.JSON[In, Out](target))}
}

// streamBuilder binds a typed stream callback and configures its shared RPC route.
type streamBuilder[In, Delta, Out any] struct{ builder *rpcBuilder[In, Out] }

// Access sets service access and copies the allowlist, as in Plugin.RPC.
//
//	stream := rpc.StreamJSON[ExportRequest, ExportProgress, ExportResult]("/export")
//	p.RPCStream(stream).Access(rpc.AccessPublic).
//		Handle(func(c *sdk.RPCContext, req ExportRequest, emit func(ExportProgress) error) (ExportResult, error) {
//			return ExportResult{}, emit(ExportProgress{Stage: "finished"})
//		})
func (b *streamBuilder[In, Delta, Out]) Access(a rpc.Access, ids ...string) *streamBuilder[In, Delta, Out] {
	b.builder.Access(a, ids...)
	return b
}

// Permission requires any of the specified permissions. A zero value clears them.
//
//	stream := rpc.StreamJSON[ExportRequest, ExportProgress, ExportResult]("/export")
//	p.RPCStream(stream).Permission(permission.Admin).
//		Handle(func(c *sdk.RPCContext, req ExportRequest, emit func(ExportProgress) error) (ExportResult, error) {
//			return ExportResult{}, emit(ExportProgress{Stage: "finished"})
//		})
func (b *streamBuilder[In, Delta, Out]) Permission(required permissionapi.Permission) *streamBuilder[In, Delta, Out] {
	b.builder.Permission(required)
	return b
}

// Priority sets discovery and execution order, with lower values first.
//
//	stream := rpc.StreamJSON[ExportRequest, ExportProgress, ExportResult]("/export")
//	p.RPCStream(stream).Priority(10).
//		Handle(func(c *sdk.RPCContext, req ExportRequest, emit func(ExportProgress) error) (ExportResult, error) {
//			return ExportResult{}, emit(ExportProgress{Stage: "finished"})
//		})
func (b *streamBuilder[In, Delta, Out]) Priority(priority int32) *streamBuilder[In, Delta, Out] {
	b.builder.Priority(priority)
	return b
}

// Reentrant permits reentry subject to Core access and depth checks.
//
//	stream := rpc.StreamJSON[ExportRequest, ExportProgress, ExportResult]("/export")
//	p.RPCStream(stream).Reentrant().
//		Handle(func(c *sdk.RPCContext, req ExportRequest, emit func(ExportProgress) error) (ExportResult, error) {
//			return ExportResult{}, emit(ExportProgress{Stage: "finished"})
//		})
func (b *streamBuilder[In, Delta, Out]) Reentrant() *streamBuilder[In, Delta, Out] {
	b.builder.Reentrant()
	return b
}

// Optional lets callers skip the method on Unavailable, DeadlineExceeded or NotFound.
//
//	stream := rpc.StreamJSON[ExportRequest, ExportProgress, ExportResult]("/export")
//	p.RPCStream(stream).Optional().
//		Handle(func(c *sdk.RPCContext, req ExportRequest, emit func(ExportProgress) error) (ExportResult, error) {
//			return ExportResult{}, emit(ExportProgress{Stage: "finished"})
//		})
func (b *streamBuilder[In, Delta, Out]) Optional() *streamBuilder[In, Delta, Out] {
	b.builder.Optional()
	return b
}

// Handle binds the callback. Run resolves the delta schema, and each call has its own sequence.
//
//	stream := rpc.StreamJSON[ExportRequest, ExportProgress, ExportResult]("/export")
//	p.RPCStream(stream).Handle(func(c *sdk.RPCContext, req ExportRequest, emit func(ExportProgress) error) (ExportResult, error) {
//		return ExportResult{}, emit(ExportProgress{Stage: "finished"})
//	})
func (b *streamBuilder[In, Delta, Out]) Handle(handler streamHandler[In, Delta, Out]) {
	registration := b.builder.builder
	registration.Scope.plugin.checkRegistration()
	registration.Handles++
	registration.Prepare = func() (serviceRoute, error) {
		if handler == nil {
			return serviceRoute{}, errors.New("stream handler is nil")
		}

		// 1. Resolve the delta schema and validator for this registration.
		id, version, err := registry.JSONType[Delta]()
		if err != nil {
			return serviceRoute{}, err
		}
		schemas := registration.Scope.plugin.services.Schemas
		id = registry.SchemaID(schemas, registration.Scope.plugin.binding.Entry, id)
		schema, err := bindPayloadSchema[Delta](registration.Scope.plugin, id, false)
		if err != nil {
			return serviceRoute{}, err
		}
		registration.DeltaSchemaID, registration.DeltaSchemaVersion = id, version

		// 2. Reuse final-response encoding and bind the authenticated stream ID per call.
		return b.builder.prepareJSON(func(c serviceView, in In) (Out, error) {
			var zero Out
			if err := registry.RequireCapability(c, rpc.CapabilityStream); err != nil {
				return zero, err
			}
			streamID := registry.StreamID(c)
			if streamID == "" {
				return zero, errcode.InvalidArgument.New("stream invocation is missing stream_id")
			}

			var sequence uint64
			var emitMu sync.Mutex // Serialize emit calls and advance only after acknowledgment.
			emit := func(delta Delta) error {
				emitMu.Lock()
				defer emitMu.Unlock()

				// 1. Validate the delta before sending it.
				data, err := json.Marshal(delta)
				if err != nil {
					return fmt.Errorf("encode stream delta: %w", err)
				}
				if err := registry.ValidateJSON(schema, data); err != nil {
					return fmt.Errorf("validate stream delta: %w", err)
				}

				// 2. Advance the sequence after acknowledgment.
				_, err = registry.Proto[*pb.ServiceStreamDeltaRequest, *pb.ServiceStreamDeltaResponse](wire.ServiceStreamEmit).Call(c, &pb.ServiceStreamDeltaRequest{StreamId: streamID, Sequence: sequence, Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_JSON, SchemaId: id, SchemaVersion: version, Payload: data})
				if err == nil {
					sequence++
				}
				return err
			}
			return handler(&RPCContext{c}, in, emit)
		})
	}
}

var _ Builder[streamHandler[int, int, int]] = (*streamBuilder[int, int, int])(nil)
