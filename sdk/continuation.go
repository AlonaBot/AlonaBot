package sdk

import (
	"context"
	"sync"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	"google.golang.org/protobuf/proto"
)

type continuationFunction struct {
	routeID string
	fn      func(*ContinuationContext) error
	expiry  *time.Timer // drops the callback if Core never resends; nil until registration succeeds
}
type continuationFunctions struct {
	mu        sync.Mutex
	functions map[uint64]*continuationFunction // call IDs are scoped to this Session
	closed    bool                             // set when the Session ends; later registrations are refused
}

// newContinuationFunctions creates the callback table of one Session and clears it when lifetime ends.
func newContinuationFunctions(lifetime context.Context) *continuationFunctions {
	f := &continuationFunctions{functions: make(map[uint64]*continuationFunction)}
	context.AfterFunc(lifetime, f.close)
	return f
}

// close stops every expiry timer and drops all callbacks of the ended Session.
func (f *continuationFunctions) close() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
	for callID, entry := range f.functions {
		if entry.expiry != nil {
			entry.expiry.Stop()
		}
		delete(f.functions, callID)
	}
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
	c.continuations.mu.Lock()
	if c.continuations.closed {
		c.continuations.mu.Unlock()
		return errcode.Unavailable.New("plugin Session has ended")
	}
	c.continued = true
	c.continuations.functions[c.inbound.CallID] = &continuationFunction{routeID: c.inbound.Target, fn: fn}
	c.continuations.mu.Unlock()
	registered := &pb.ContinuationStartResponse{}
	if err := c.callContinuation(wire.ServiceContinuationStart, &pb.ContinuationStartRequest{}, registered); err != nil {
		c.discardContinuation()
		return err
	}

	// Core ends the continuation by this handler's deadline plus timeout_ms; past that the callback can never run.
	wait := time.Duration(registered.GetTimeoutMs()) * time.Millisecond
	if deadline, ok := c.ctx.Deadline(); ok {
		wait += time.Until(deadline)
	}
	c.continuations.expire(c.inbound.CallID, wait)
	return nil
}

// expire drops the callback registered by callID after wait unless take or discard removes it first.
func (f *continuationFunctions) expire(callID uint64, wait time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	entry, ok := f.functions[callID]
	if !ok {
		return
	}
	entry.expiry = time.AfterFunc(wait, func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.functions[callID] == entry {
			delete(f.functions, callID)
		}
	})
}

// take removes and returns the callback registered by callID for routeID.
// It reports false if no callback was registered for that call and route.
func (f *continuationFunctions) take(callID uint64, routeID string) (func(*ContinuationContext) error, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	entry, ok := f.functions[callID]
	if !ok || entry.routeID != routeID {
		return nil, false
	}
	delete(f.functions, callID)
	if entry.expiry != nil {
		entry.expiry.Stop()
	}
	return entry.fn, true
}

// discardContinuation removes only the callback registered for this call ID.
func (c *invocation) discardContinuation() {
	if c.continuations == nil {
		return
	}
	c.continuations.mu.Lock()
	defer c.continuations.mu.Unlock()
	if entry, ok := c.continuations.functions[c.inbound.CallID]; ok && entry.expiry != nil {
		entry.expiry.Stop()
	}
	delete(c.continuations.functions, c.inbound.CallID)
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
	next := &invocation{plugin: c.plugin, subID: c.subID, profileID: c.profileID, presetID: c.presetID, config: c.config, ctx: c.ctx, inbound: c.inbound, event: result.Event, continuation: true}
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
		return &errcode.Error{Code: errcode.Code(validate.PublicCode(failure.GetCode())), Message: failure.GetSafeMessage()}
	}

	if err := registry.Decode(response.Payload, result); err != nil {
		return errcode.Internal.New(err.Error())
	}
	return nil
}
