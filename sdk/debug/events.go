package debug

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/AlonaBot/AlonaBot/contracts/debugapi"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/shared/debugevent"
	"github.com/AlonaBot/AlonaBot/internal/shared/httpapi"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/convert"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	"google.golang.org/protobuf/encoding/protojson"
)

// Reply contains an actual Adapter send or edit result.
type Reply struct {
	TraceID, Operation, InstanceID, AccountID, Session string
	Chain                                              message.Chain
	Result                                             *message.SendResult
	Err                                                *errcode.Error
}

// Outcome contains a handler result, including any business error.
type Outcome struct {
	TraceID           string
	PluginID, RouteID string
	Waiting           bool
	Err               *errcode.Error
}

const (
	// PhaseAdmission identifies the permission, lifecycle and routing checks before a handler call.
	PhaseAdmission = debugapi.PhaseAdmission
	// PhaseArguments identifies command argument parsing before a handler call.
	PhaseArguments = debugapi.PhaseArguments
)

// Diagnostic describes a failure before a handler call, in PhaseAdmission or PhaseArguments.
type Diagnostic struct {
	Phase                      debugapi.Phase
	TraceID, PluginID, RouteID string
	Err                        *errcode.Error
}

// EventResult contains the traces, replies, handler outcomes and pre-call diagnostics of an event.
type EventResult struct {
	TraceIDs    []string
	Waiting     bool
	Replies     []Reply
	Outcomes    []Outcome
	Diagnostics []Diagnostic
}

// Inject submits a standard event to Core for its normal routing and permission checks.
//
//	result, err := client.Inject(ctx, event)
//
// The event must identify a running instance. Replies identify their destination
// by chat SID. If decoding fails, Inject returns the results decoded so far.
func (c *Client) Inject(ctx context.Context, event *message.Event) (EventResult, error) {
	encoded, err := convert.EventToProto(event)
	if err != nil {
		return EventResult{}, err
	}
	raw, err := protojson.Marshal(encoded)
	if err != nil {
		return EventResult{}, err
	}
	raw, err = c.request(ctx, http.MethodPost, httpapi.Prefix+"/debug/events", debugapi.EventRequest{Event: raw})
	if err != nil {
		return EventResult{}, err
	}
	var response debugevent.Result
	if err := json.Unmarshal(raw, &response); err != nil {
		return EventResult{}, err
	}
	result := EventResult{TraceIDs: response.TraceIDs, Waiting: response.Waiting}
	for _, o := range response.Outcomes {
		failure, err := eventError(o.Error)
		if err != nil {
			return result, err
		}
		result.Outcomes = append(result.Outcomes, Outcome{TraceID: o.TraceID, PluginID: o.PluginID, RouteID: o.RouteID, Waiting: o.Waiting, Err: failure})
	}
	for _, diagnostic := range response.Diagnostics {
		failure, err := eventError(diagnostic.Error)
		if err != nil {
			return result, err
		}
		result.Diagnostics = append(result.Diagnostics, Diagnostic{Phase: diagnostic.Phase, TraceID: diagnostic.TraceID, PluginID: diagnostic.PluginID, RouteID: diagnostic.RouteID, Err: failure})
	}
	for _, reply := range response.Replies {
		target, err := convert.TargetToProto(reply.Session)
		if err != nil {
			return result, err
		}
		target.AdapterId, target.AccountId = reply.AdapterID, reply.AccountID

		chain := &pb.MessageChain{}
		if err := protojson.Unmarshal(reply.Chain, chain); err != nil {
			return result, err
		}
		var receipt *message.SendResult
		if len(reply.Result) > 0 {
			value := &pb.SendResult{}
			if err := protojson.Unmarshal(reply.Result, value); err != nil {
				return result, err
			}
			receipt = convert.SendResultFromProto(value)
		}
		failure, err := eventError(reply.Error)
		if err != nil {
			return result, err
		}
		result.Replies = append(result.Replies, Reply{TraceID: reply.TraceID, Operation: reply.Operation, InstanceID: target.AdapterInstanceId, AccountID: reply.AccountID, Session: reply.Session, Chain: convert.ChainFromProto(chain, target), Result: receipt, Err: failure})
	}
	return result, nil
}

// eventError decodes the structured SDK error, or returns nil when absent.
func eventError(failure *debugapi.Error) (*errcode.Error, error) {
	if failure == nil {
		return nil, nil
	}
	value := &pb.ErrorInfo{}
	if err := protojson.Unmarshal(failure.Details, value); err != nil {
		return nil, err
	}
	return convert.ErrorFromProto(value), nil
}
