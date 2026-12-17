package action

import (
	"context"
	"encoding/json"
	"fmt"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/sdk/adapter"
	"github.com/AlonaBot/AlonaBot/sdk/internal/platform"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/AlonaBot/AlonaBot/sdk/tool"
)

const (
	// ReadOnly describes queries without side effects.
	ReadOnly = tool.ReadOnly
	// Write describes a change to platform state.
	Write = tool.Write
	// Destructive describes irreversible or destructive operations.
	Destructive = tool.Destructive
)

// ChatDefinition binds only handlers that accept a conversation target.
type ChatDefinition[P, R any] struct{ Definition[P, R] }

// AccountDefinition binds only handlers without a conversation target.
type AccountDefinition[P, R any] struct{ Definition[P, R] }

// Chat declares a version 1 action for one conversation.
//
//	def, lookup := action.Chat[GetGroupInfo, Group](onebot).Export()
//
// See https://alonabot.github.io/en/docs/develop/adapter.
func Chat[P, R any](ns adapter.Namespace) ChatDefinition[P, R] {
	return ChatDefinition[P, R]{newDefinition[P, R](ns, ScopeChat)}
}

// Account declares an action for one account without a conversation.
//
//	def, lookup := action.Account[Empty, User](platform).Name("get_me").Export()
//
// See https://alonabot.github.io/en/docs/develop/adapter.
func Account[P, R any](ns adapter.Namespace) AccountDefinition[P, R] {
	return AccountDefinition[P, R]{newDefinition[P, R](ns, ScopeAccount)}
}

// newDefinition derives the wire name without stripping Go type suffixes.
func newDefinition[P, R any](ns adapter.Namespace, scope Scope) Definition[P, R] {
	return Definition[P, R]{prefix: ns, name: platform.Identifier[P](), version: 1, scope: scope}
}

// snapshotExample captures nested maps and slices now, not at a later freeze.
func (d *Definition[P, R]) snapshotExample(p P) {
	raw, err := json.Marshal(p)
	if err != nil {
		d.exampleErr = fmt.Errorf("action %q example: %w", d.name, err)
		return
	}
	d.example = string(raw)
}

// Name fixes the local wire identity independently of the parameter type.
func (d ChatDefinition[P, R]) Name(name string) ChatDefinition[P, R] { d.name = name; return d }

// Name fixes the local wire identity independently of the parameter type.
func (d AccountDefinition[P, R]) Name(name string) AccountDefinition[P, R] { d.name = name; return d }

// Version selects an explicit nonzero protocol version.
func (d ChatDefinition[P, R]) Version(v uint32) ChatDefinition[P, R] { d.version = v; return d }

// Version selects an explicit nonzero protocol version.
func (d AccountDefinition[P, R]) Version(v uint32) AccountDefinition[P, R] { d.version = v; return d }

// Description supplies the purpose shown in the instance catalog.
func (d ChatDefinition[P, R]) Description(text string) ChatDefinition[P, R] {
	d.description = text
	return d
}

// Description supplies the purpose shown in the instance catalog.
func (d AccountDefinition[P, R]) Description(text string) AccountDefinition[P, R] {
	d.description = text
	return d
}

// Example supplies a typed input sample for discovery and schema validation.
func (d ChatDefinition[P, R]) Example(p P) ChatDefinition[P, R] { d.snapshotExample(p); return d }

// Example supplies a typed input sample for discovery and schema validation.
func (d AccountDefinition[P, R]) Example(p P) AccountDefinition[P, R] { d.snapshotExample(p); return d }

// Effect describes possible side effects without granting access.
func (d ChatDefinition[P, R]) Effect(effect tool.Effect) ChatDefinition[P, R] {
	d.effect = pb.ToolEffect(effect)
	return d
}

// Effect describes possible side effects without granting access.
func (d AccountDefinition[P, R]) Effect(effect tool.Effect) AccountDefinition[P, R] {
	d.effect = pb.ToolEffect(effect)
	return d
}

// Export returns the declaration and a directly callable typed function.
func (d ChatDefinition[P, R]) Export() (ChatDefinition[P, R], func(Caller, P) (R, error)) {
	return d, d.Call
}

// Export returns the declaration and a directly callable typed function.
func (d AccountDefinition[P, R]) Export() (AccountDefinition[P, R], func(Caller, P) (R, error)) {
	return d, d.Call
}

// Handle checks the instance, conversation, parameters and result before type erasure.
func (d ChatDefinition[P, R]) Handle[I adapter.Instance](fn func(I, context.Context, adapter.ChatTarget, P) (R, error)) adapter.ActionBinding[I] {
	if fn == nil {
		return d.HandleResult[I](nil)
	}
	return d.HandleResult(func(i I, ctx context.Context, target adapter.ChatTarget, p P) (*Result[R], error) {
		value, err := fn(i, ctx, target, p)
		return Value(value), err
	})
}

// Handle checks the instance, parameters and result without accepting a chat argument.
func (d AccountDefinition[P, R]) Handle[I adapter.Instance](fn func(I, context.Context, P) (R, error)) adapter.ActionBinding[I] {
	if fn == nil {
		return d.HandleResult[I](nil)
	}
	return d.HandleResult(func(i I, ctx context.Context, p P) (*Result[R], error) {
		value, err := fn(i, ctx, p)
		return Value(value), err
	})
}

// HandleResult preserves an optional response body and platform-specific fields.
func (d ChatDefinition[P, R]) HandleResult[I adapter.Instance](fn func(I, context.Context, adapter.ChatTarget, P) (*Result[R], error)) adapter.ActionBinding[I] {
	return registry.BindAction(d.Declaration(), fn == nil, func(i I, ctx context.Context, sid string, p P) (*Result[R], error) {
		target, err := adapter.ParseChatTarget(sid)
		if err != nil {
			return nil, err
		}
		return fn(i, ctx, target, p)
	})
}

// HandleResult preserves an optional response body and platform-specific fields.
func (d AccountDefinition[P, R]) HandleResult[I adapter.Instance](fn func(I, context.Context, P) (*Result[R], error)) adapter.ActionBinding[I] {
	return registry.BindAction(d.Declaration(), fn == nil, func(i I, ctx context.Context, _ string, p P) (*Result[R], error) {
		return fn(i, ctx, p)
	})
}
