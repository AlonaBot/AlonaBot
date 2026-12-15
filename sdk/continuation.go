package sdk

import (
	"context"
	"sync"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	"google.golang.org/protobuf/proto"
)

type continuationFunction struct {
	routeID string
	fn      func(*ContinuationContext) error
}
type continuationFunctions struct {
	mu        sync.Mutex
	functions map[uint64]continuationFunction // call IDs are scoped to this Session
}

// Continue requests one follow-up callback after the original handler succeeds.
func (c *invocation) Continue(fn func(*ContinuationContext) error) error {
	c.continueMu.Lock()
	defer c.continueMu.Unlock()
	if !c.active.Load() || !c.inHandler || c.continuation || c.continued || c.continuations == nil {
		return errcode.FailedPrecondition.New("continuation requires an active original Handler and may only be requested once")
	}
	if fn == nil {
		return errcode.InvalidArgument.New("continuation function is nil")
	}
	c.continued = true
	c.continuations.mu.Lock()
	c.continuations.functions[c.inbound.CallID] = continuationFunction{routeID: c.inbound.Target, fn: fn}
	c.continuations.mu.Unlock()
	err := c.callContinuation(wire.ServiceContinuationStart, &pb.ContinuationStartRequest{}, &pb.ContinuationStartResponse{})
	if err != nil {
		c.discardContinuation()
	}
	return err
}

// discardContinuation removes only the callback registered for this call ID.
func (c *invocation) discardContinuation() {
	if c.continuations == nil {
		return
	}
	c.continuations.mu.Lock()
	delete(c.continuations.functions, c.inbound.CallID)
	c.continuations.mu.Unlock()
}

// Wait returns a view of the next event from the same actor and chat, with the current call lifetime and config snapshot.
func (c *invocation) Wait(timeout time.Duration) (*ContinuationContext, error) {
	if !c.active.Load() || !c.continuation {
		return nil, errcode.FailedPrecondition.New("wait requires an active continuation Handler")
	}
	millis := timeout / time.Millisecond
	if millis < 1 || millis > time.Duration(^uint32(0)) {
		return nil, errcode.InvalidArgument.New("wait timeout is out of range")
	}
	result := &pb.WaitResponse{}
	if err := c.callContinuation(wire.ServiceWait, &pb.WaitRequest{TimeoutMs: uint32(millis)}, result); err != nil {
		return nil, err
	}
	next := &invocation{plugin: c.plugin, subID: c.subID, profileID: c.profileID, config: c.config, ctx: c.ctx, inbound: c.inbound, event: result.Event, continuation: true}
	next.active.Store(true)
	// The matched event supplies the new actor and target. Child requests retain the continuation as their parent.
	context.AfterFunc(c.ctx, func() { next.active.Store(false) })
	return next.continuationView(), nil
}

// Text returns plain text from a message.created event, or an empty string.
func (c *invocation) Text() string {
	event := c.Event()
	if event != nil && event.Type == "message.created" {
		if payload, ok := event.Payload.(*message.CreatedPayload); ok {
			return payload.Chain.Text()
		}
	}
	return ""
}

// callContinuation calls Core with this handler's parent identity and deadline and decodes a successful response.
func (c *invocation) callContinuation(target string, request, result proto.Message) error {
	// 1. Require a ready Session and encode the request before sending.
	session, err := registry.WireSession(c.ctx)
	if err != nil {
		return err
	}
	payload, err := registry.EncodeProtoPayload(request)
	if err != nil {
		return errcode.InvalidArgument.New("encode continuation request: " + err.Error())
	}

	// 2. Use the parent deadline explicitly so the normal request timeout cannot shorten a core.wait call.
	deadline, _ := c.ctx.Deadline()
	response, err := session.Call(c.ctx, wire.Request{Target: target, ParentCallID: c.inbound.CallID, TraceID: c.inbound.TraceID, Deadline: deadline,
		Payload: payload})
	if err != nil {
		failure := err.(*wire.CallError).ErrorInfo
		return &Error{Code: errcode.Code(validate.PublicCode(failure.GetCode())), Message: failure.GetSafeMessage()}
	}

	if err := registry.Decode(response.Payload, result); err != nil {
		return errcode.Internal.New(err.Error())
	}
	return nil
}
