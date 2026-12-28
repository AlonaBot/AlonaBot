// Package pubsub publishes typed JSON events without persisting them.
//
// Declare a [Topic] with [New], and send it with [Topic.Publish].
// Register a consumer with sdk.Plugin.Subscribe and its Handle method.
//
// See [Broadcasts].
//
// [Broadcasts]: https://alonabot.github.io/en/docs/advanced/services#broadcasts
package pubsub

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	internaldecl "github.com/AlonaBot/AlonaBot/sdk/internal/declaration"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"google.golang.org/protobuf/proto"
)

// Topic binds a full topic name to its payload type. The zero value is invalid.
type Topic[T any] internaldecl.Topic[T]

// New declares a JSON topic and its payload type.
//
// Share the same declaration with the publisher and the subscribers.
//
//	notes := pubsub.New[Note]("alonabot-plugin-notebook/notes")
//
// name must have the form plugin_id/event_name. The event name is 1 to 64
// bytes, starts with a lowercase ASCII letter, and contains only lowercase
// ASCII letters, digits, underscores and dots.
func New[T any](name string) Topic[T] { return Topic[T](internaldecl.NewTopic[T](name)) }

// Publish submits a typed event to Core and returns its event ID.
//
//	eventID, err := notes.Publish(ctx, Note{Text: "Notebook updated."})
//
// T must be a named, non-generic value type and payload must encode as JSON.
// The SDK returns [errcode.InvalidArgument] for an invalid type or encoding,
// a topic without a slash, an empty part, or a different plugin's ID.
// Core returns [errcode.PermissionDenied] if the event name violates [New]'s rules.
//
// Use a ready session, inside or outside a handler. ctx controls cancellation
// and deadline. The event carries the plugin identity and no user permissions.
// A successful call confirms admission, without waiting for subscribers.
func (t Topic[T]) Publish(ctx context.Context, payload T) (eventID string, err error) {
	name := internaldecl.Topic[T](t).Name()
	pluginID, eventName, ok := strings.Cut(name, "/")
	if !ok || pluginID == "" || eventName == "" {
		return "", errcode.InvalidArgument.Errorf("invalid bus event name %q", name)
	}
	schemaID, version, err := registry.JSONType[T]()
	if err != nil {
		return "", err
	}

	// 1. Resolve the current plugin and encode an event in its namespace.
	session, err := registry.Ready(ctx)
	if err != nil {
		return "", err
	}
	identity, entry, schemas, _ := session.Runtime()
	if pluginID != identity {
		return "", errcode.InvalidArgument.Errorf("bus event %q does not belong to this plugin", name)
	}
	schemaID = registry.SchemaID(schemas, entry, schemaID)
	encoded, err := json.Marshal(payload)
	if err != nil {
		return "", &errcode.Error{Code: errcode.InvalidArgument, Message: "encode bus event payload: " + err.Error()}
	}
	request := &pb.PublishRequest{EventName: name, SchemaId: schemaID, SchemaVersion: version, Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_JSON, Payload: encoded}
	encoded, err = proto.Marshal(request)
	if err != nil {
		return "", &errcode.Error{Code: errcode.InvalidArgument, Message: "encode publish request: " + err.Error()}
	}

	// 2. Publish as an independent call so subscribers receive no parent user identity.
	response, err := session.Wire().Call(ctx, wire.Request{Target: wire.ServiceBusPublish,
		Payload: wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF, SchemaID: validate.SchemaID(request), SchemaVersion: registry.SchemaVersion, Bytes: encoded}})
	if err != nil {
		message := err.Error()
		var callError *wire.CallError
		if errors.As(err, &callError) {
			message = callError.ErrorInfo.GetSafeMessage()
		}
		return "", &errcode.Error{Code: errcode.Code(validate.PublicCode(wire.CodeOf(err))), Message: message}
	}
	result := &pb.PublishResponse{}
	if err := registry.Decode(response.Payload, result); err != nil {
		return "", &errcode.Error{Code: errcode.Internal, Message: err.Error()}
	}
	return result.GetEventId(), nil
}
