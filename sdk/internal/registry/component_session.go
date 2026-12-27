package registry

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync/atomic"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
)

type componentContextKey struct{}

// Component holds the runtime state shared by all clients of one launch.
type Component struct {
	active       atomic.Pointer[Activation]
	Translations atomic.Pointer[Translations]
	profiles     atomic.Pointer[profileBinding]
	Level        slog.LevelVar
	Log          slog.Handler
	Source       []slog.Attr
	InProcess    bool
}

// ProfileSource reads overrides from the same revision as the plugin's base configuration.
type ProfileSource interface {
	Overrides() map[string]map[string]json.RawMessage
}

type profileBinding struct{ source ProfileSource }

// BindProfiles publishes the live configuration source to concurrent background readers.
func (s *Component) BindProfiles(source ProfileSource) {
	s.profiles.Store(&profileBinding{source: source})
}

// Activate publishes the launch resources before the wire read loop starts.
func (s *Component) Activate(a Activation) { s.active.Store(&a) }

// Activation publishes immutable launch resources alongside the lifecycle owner's live gates.
type Activation struct {
	Wire            *wire.Session
	Ack             *pb.HelloAck
	Ready, Stopping *atomic.Bool
	PluginID, Entry string
	Schemas         map[string][]byte
	InferSchemas    bool
}

var standalone atomic.Pointer[Component]

// Publish makes a standalone component available to background callers.
func (s *Component) Publish() { standalone.Store(s) }

// Withdraw clears the process default only if this launch still owns it.
func (s *Component) Withdraw() { standalone.CompareAndSwap(s, nil) }

// Context associates callbacks with their owning component.
func (s *Component) Context(ctx context.Context) context.Context {
	return context.WithValue(ctx, componentContextKey{}, s)
}

// componentFor selects the explicit callback component or the standalone process default.
func componentFor(ctx context.Context) *Component {
	if s, ok := ctx.Value(componentContextKey{}).(*Component); ok {
		return s
	}
	return standalone.Load()
}

// PluginID returns the identity bound to an incoming callback.
func PluginID(ctx context.Context) string {
	return ctx.Value(componentContextKey{}).(*Component).active.Load().PluginID
}

// ReadySession exposes the wire connection and read-only schemas from one activation.
type ReadySession struct{ activation *Activation }

// Wire returns the connection selected for this call.
func (s ReadySession) Wire() *wire.Session { return s.activation.Wire }

// Runtime returns the identity and borrowed schemas for this call.
func (s ReadySession) Runtime() (string, string, map[string][]byte, bool) {
	a := s.activation
	return a.PluginID, a.Entry, a.Schemas, a.InferSchemas
}

// WireSession returns the ready wire session for ctx, or FailedPrecondition when unavailable.
func WireSession(ctx context.Context) (*wire.Session, error) {
	s, err := Ready(ctx)
	if err != nil {
		return nil, err
	}
	return s.Wire(), nil
}

// Ready selects and checks one activation for the entire call.
func Ready(ctx context.Context) (ReadySession, error) {
	return componentFor(ctx).ready()
}

// ready checks the selected launch even if the process default changes concurrently.
func (runtime *Component) ready() (ReadySession, error) {
	if runtime == nil {
		return ReadySession{}, &errcode.Error{Code: errcode.FailedPrecondition, Message: "plugin session is not active"}
	}
	a := runtime.active.Load()
	if a == nil || !a.Ready.Load() || a.Stopping.Load() {
		return ReadySession{}, &errcode.Error{Code: errcode.FailedPrecondition, Message: "plugin session is not active"}
	}
	select {
	case <-a.Wire.Done():
		return ReadySession{}, &errcode.Error{Code: errcode.FailedPrecondition, Message: "plugin session has stopped"}
	default:
		return ReadySession{a}, nil
	}
}

// RequireCapability requires an active Session that negotiated version 1 of name.
func RequireCapability(ctx context.Context, name string) error {
	s, err := Ready(ctx)
	if err != nil {
		return err
	}
	return s.RequireCapability(name)
}

// RequireCapability checks version 1 against this connection's handshake.
func (s ReadySession) RequireCapability(name string) error {
	a := s.activation
	for _, capability := range a.Ack.GetCapabilityIntersection() {
		if capability.GetName() == name && capability.GetVersion() == 1 {
			return nil
		}
	}
	return errcode.Unsupported.Errorf("protocol capability %s@1 is not negotiated", name)
}

// ProfileOverrides copies the override maps and JSON values from the Session snapshot, or returns an empty map if no snapshot exists.
func ProfileOverrides(ctx context.Context) (map[string]map[string]json.RawMessage, error) {
	session := componentFor(ctx)
	if session == nil {
		return nil, errcode.FailedPrecondition.New("plugin session is not ready")
	}
	binding := session.profiles.Load()
	if binding == nil {
		return nil, errcode.FailedPrecondition.New("plugin session is not ready")
	}

	result := make(map[string]map[string]json.RawMessage)
	for id, fields := range binding.source.Overrides() {
		result[id] = make(map[string]json.RawMessage, len(fields))
		for key, value := range fields {
			result[id][key] = append(json.RawMessage(nil), value...)
		}
	}
	return result, nil
}

// ConfigSession requires the caller's configuration source to belong to the active launch.
func ConfigSession(ctx context.Context, source ProfileSource) (ReadySession, error) {
	runtime := componentFor(ctx)
	session, err := runtime.ready()
	if err != nil {
		return ReadySession{}, err
	}
	binding := runtime.profiles.Load()
	if binding == nil || binding.source != source {
		return ReadySession{}, errcode.FailedPrecondition.New("configuration belongs to a different plugin session")
	}
	return session, nil
}
