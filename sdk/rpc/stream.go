package rpc

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	internaldecl "github.com/AlonaBot/AlonaBot/sdk/internal/declaration"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
)

// Stream binds a JSON service to its input, delta and result types. The zero value is invalid.
type Stream[In, Delta, Out any] internaldecl.Stream[In, Delta, Out]

// StreamJSON declares a JSON service with typed deltas and a final result.
//
//	search := rpc.StreamJSON[SearchInput, SearchDelta, SearchResult]("alonabot-plugin-search/search")
//
// Use a full target to call. A provider may register /name for its own plugin.
// The input, delta and output types must have schemas available to the session.
func StreamJSON[In, Delta, Out any](target string) Stream[In, Delta, Out] {
	return Stream[In, Delta, Out](internaldecl.NewStream[In, Delta, Out](target))
}

// Call delivers deltas in sequence to onDelta and returns the final result.
//
//	result, err := search.Call(ctx, SearchInput{Query: "Go"}, func(delta SearchDelta) error {
//		fmt.Println(delta.Match)
//		return nil
//	})
//
// onDelta must be non-nil. Its error cancels the in-flight call and is joined
// with any call error. A valid final payload may still accompany an error.
// The session must support [CapabilityStream]. Each callback must return
// before the next delta can be acknowledged.
func (s Stream[In, Delta, Out]) Call(ctx context.Context, in In, onDelta func(Delta) error) (Out, error) {
	var zero Out
	target := internaldecl.Stream[In, Delta, Out](s).Target()
	if target == "" {
		return zero, errcode.InvalidArgument.New("invalid stream declaration")
	}
	if onDelta == nil {
		return zero, errcode.InvalidArgument.New("stream callback is nil")
	}
	if _, err := registry.ActiveParent(ctx); err != nil {
		return zero, err
	}

	// 1. Resolve the delta schema on a session that supports streaming.
	if err := registry.RequireCapability(ctx, CapabilityStream); err != nil {
		return zero, err
	}
	session, err := registry.Session(ctx)
	if err != nil {
		return zero, err
	}
	schemaID, version, err := registry.JSONType[Delta]()
	if err != nil {
		return zero, err
	}
	_, entry, schemas, inferSchemas := registry.Runtime(ctx)
	schemaID = registry.SchemaID(schemas, entry, schemaID)
	schema, err := registry.ResolveCallSchema[Delta](schemas, schemaID, inferSchemas)
	if err != nil {
		return zero, err
	}

	// 2. Register the serialized receiver before calling, so it can accept the first delta.
	id := fmt.Sprintf("%x", randomStreamID())
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	var callbackErr error
	var mu sync.Mutex
	var sequence uint64
	var closed bool
	deliver := func(delta *pb.ServiceStreamDeltaRequest) error {
		mu.Lock()
		defer mu.Unlock()
		if closed {
			return errcode.NotFound.New("stream call is no longer active")
		}
		if delta.Sequence != sequence {
			return errcode.InvalidArgument.New("stream sequence mismatch")
		}
		if delta.Encoding != pb.PayloadEncoding_PAYLOAD_ENCODING_JSON || delta.SchemaId != schemaID || delta.SchemaVersion != version {
			return errcode.InvalidArgument.New("stream delta schema mismatch")
		}
		if err := registry.ValidateJSON(schema, delta.Payload); err != nil {
			return errcode.InvalidArgument.New("invalid stream delta")
		}
		var value Delta
		if err := json.Unmarshal(delta.Payload, &value); err != nil {
			return fmt.Errorf("decode stream delta: %w", err)
		}
		if callbackErr != nil {
			return callbackErr
		}
		callbackErr = onDelta(value)
		if callbackErr != nil {
			cancel()
			return callbackErr
		}
		sequence++
		return nil
	}
	unregister := registry.RegisterStream(session, id, deliver)
	defer unregister()

	// 3. Call on the same session, then lock the receiver to close it and collect the callback error.
	out, callErr := JSON[In, Out](target).callJSON(child, session, in, id)
	mu.Lock()
	defer mu.Unlock()
	closed = true
	return out, errors.Join(callErr, callbackErr)
}

// randomStreamID creates a 128-bit receiver ID scoped to the session and in-flight call.
func randomStreamID() [16]byte {
	var value [16]byte
	rand.Read(value[:])
	return value
}
