// Package pubsub declares and publishes typed, non-persistent JSON events.
package pubsub

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	internaldecl "github.com/AlonaBot/AlonaBot/sdk/internal/declaration"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"google.golang.org/protobuf/proto"
)

// Event binds a full topic name to its payload type. The zero value is invalid.
type Event[T any] internaldecl.Topic[T]

// Topic declares a JSON event and its payload type.
//
//	notes := pubsub.Topic[Note]("notebook/notes")
//
// name must have the form plugin_id/event_name.
func Topic[T any](name string) Event[T] { return Event[T](internaldecl.NewTopic[T](name)) }

// Publish 从具名载荷类型推导 Schema 标识与版本，发布本插件命名空间内的事件。
// 返回值只确认 Core 已完成发布准入。Handler 内外均可调用；ctx 只传递取消和期限，不继承用户权限。
func (e Event[T]) Publish(ctx context.Context, payload T) (eventID string, err error) {
	name := internaldecl.Topic[T](e).Name()
	pluginID, eventName, ok := strings.Cut(name, "/")
	if !ok || pluginID == "" || eventName == "" {
		return "", errcode.InvalidArgument.Errorf("invalid bus event name %q", name)
	}
	schemaID, version, err := registry.JSONType[T]()
	if err != nil {
		return "", err
	}

	// 1. 复用 Session ready gate，以当前插件身份编码 JSON 和发布请求。
	session, err := registry.Session(ctx)
	if err != nil {
		return "", err
	}
	identity, entry, schemas := registry.Runtime(ctx)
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

	// 2. 独立请求不设置 parent_call_id、trace_id 或可信调用附件。
	response, err := session.Call(ctx, wire.Request{Target: wire.ServiceBusPublish,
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
