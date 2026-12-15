// Package conversation stores each plugin's history as JSON objects in Core.
//
// Use [Append] to record entries, [List] to read them by sequence number and [Clear] to erase a history. Pass a context from an active component. Each key belongs to the calling plugin and must contain 1 to 256 bytes of valid UTF-8.
//
// See [Store conversation history].
//
// [Store conversation history]: https://alonabot.github.io/en/docs/advanced/llm#store-conversation-history
package conversation

import (
	"context"
	"encoding/json"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"google.golang.org/protobuf/proto"
)

// Entry contains a sequence number and the original JSON for one history entry.
type Entry struct {
	Seq   uint64
	Entry json.RawMessage
}

// Append writes JSON objects in one transaction and returns the last sequence number assigned.
//
//	lastSeq, err := conversation.Append(ctx, "support/42", json.RawMessage(`{"role":"user","content":"Hello"}`))
//
// Supply at least one entry. Core returns [errcode.InvalidArgument] for an invalid key or an entry that is not a JSON object.
func Append(ctx context.Context, key string, entries ...json.RawMessage) (lastSeq uint64, err error) {
	request := &pb.ConversationAppendRequest{ConversationKey: key, EntriesJson: make([]string, len(entries))}
	for i, entry := range entries {
		request.EntriesJson[i] = string(entry)
	}
	result := &pb.ConversationAppendResponse{}
	if err := callConversation(ctx, wire.ServiceConversationAppend, request, result); err != nil {
		return 0, err
	}
	return result.LastSeq, nil
}

// List reads a page of history in ascending sequence order, starting at fromSeq.
//
//	entries, next, more, err := conversation.List(ctx, "support/42", 0)
//
// Zero starts at sequence 1. If more is true, pass nextSeq to read the next page.
// An invalid key returns [errcode.InvalidArgument].
func List(ctx context.Context, key string, fromSeq uint64) (entries []Entry, nextSeq uint64, more bool, err error) {
	result := &pb.ConversationListResponse{}
	if err := callConversation(ctx, wire.ServiceConversationList, &pb.ConversationListRequest{ConversationKey: key, FromSeq: fromSeq}, result); err != nil {
		return nil, 0, false, err
	}
	for _, entry := range result.Entries {
		entries = append(entries, Entry{Seq: entry.Seq, Entry: json.RawMessage(entry.EntryJson)})
	}
	return entries, result.GetNextSeq(), result.NextSeq != nil, nil
}

// Clear deletes all entries under key. A missing history succeeds.
//
//	err := conversation.Clear(ctx, "support/42")
//
// An invalid key returns [errcode.InvalidArgument].
func Clear(ctx context.Context, key string) error {
	return callConversation(ctx, wire.ServiceConversationClear, &pb.ConversationClearRequest{ConversationKey: key}, &pb.ConversationClearResponse{})
}

// callConversation calls Core using the active plugin's identity and decodes the response only on success.
func callConversation(ctx context.Context, target string, request, result proto.Message) error {
	// 1. Send the request on the active Session. History belongs to the plugin, so no parent call is required.
	session, err := registry.WireSession(ctx)
	if err != nil {
		return err
	}
	encoded, err := proto.Marshal(request)
	if err != nil {
		return &sdk.Error{Code: errcode.InvalidArgument, Message: "encode conversation request: " + err.Error()}
	}
	out, callError := session.Call(ctx, wire.Request{Target: target,
		Payload: wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF, SchemaID: validate.SchemaID(request), SchemaVersion: registry.SchemaVersion, Bytes: encoded}})

	// 2. Expose Core's public error on failure or decode the successful result.
	if callError != nil {
		info := callError.(*wire.CallError).ErrorInfo
		return &sdk.Error{Code: errcode.Code(validate.PublicCode(info.GetCode())), Message: info.GetSafeMessage()}
	}
	if err := registry.Decode(out.Payload, result); err != nil {
		return &sdk.Error{Code: errcode.Internal, Message: err.Error()}
	}
	return nil
}
