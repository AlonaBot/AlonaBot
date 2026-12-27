package action

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/sdk/adapter"
	"github.com/AlonaBot/AlonaBot/sdk/internal/platform"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	"github.com/AlonaBot/AlonaBot/sdk/permission"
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

// Chat declares a version 1 action that receives a verified conversation.
//
//	def, lookup := action.Chat[GetGroupInfo, Group](onebot).Export()
//
// P must be a struct. Its Go type name becomes the local snake_case name;
// for example GetGroupInfoParams becomes get_group_info_params. Use
// [ChatDefinition.Name] to choose a name that stays the same even if P
// changes. Specify a name if more than one action uses P.
//
// R is the decoded response. CallRaw can also return the platform's JSON.
//
// See [Declare and discover an action].
//
// [Declare and discover an action]: https://alonabot.github.io/en/docs/develop/adapter-extensions#declare-and-discover-an-action
func Chat[P, R any](ns adapter.Namespace) ChatDefinition[P, R] {
	return ChatDefinition[P, R]{newDefinition[P, R](ns, adapter.ActionScopeChat)}
}

// Account declares a version 1 operation on an adapter account.
//
//	def, lookup := action.Account[Empty, User](platform).Name("get_me").Export()
//
// Unlike [Chat], the handler takes no conversation argument. If several
// actions use the same parameter struct, give each a different name.
// Core still checks the caller's identity and permission to use the account.
//
// See [Declare and discover an action].
//
// [Declare and discover an action]: https://alonabot.github.io/en/docs/develop/adapter-extensions#declare-and-discover-an-action
func Account[P, R any](ns adapter.Namespace) AccountDefinition[P, R] {
	return AccountDefinition[P, R]{newDefinition[P, R](ns, adapter.ActionScopeAccount)}
}

// newDefinition derives the wire name without stripping Go type suffixes.
func newDefinition[P, R any](ns adapter.Namespace, scope adapter.ActionScope) Definition[P, R] {
	return Definition[P, R]{prefix: ns, name: platform.Identifier[P](), version: 1, scope: scope}
}

// snapshotExample saves the JSON now. Editing maps or slices in p later
// does not change the sample. If encoding fails, the SDK reports the error
// during registration.
func (d *Definition[P, R]) snapshotExample(p P) {
	raw, err := json.Marshal(p)
	if err != nil {
		d.exampleErr = fmt.Errorf("action %q example: %w", d.name, err)
		return
	}
	d.example = string(raw)
}

// Name returns a copy with a stable local name, without the platform prefix.
//
//	def := action.Chat[GetGroupInfo, Group](onebot).Name("get_group_info")
//
// The namespace supplies the prefix. This does not register an additional
// alias for the inferred name.
func (d ChatDefinition[P, R]) Name(name string) ChatDefinition[P, R] { d.name = name; return d }

// Name returns a copy with a stable local name, without the platform prefix.
//
//	def := action.Account[Empty, User](platform).Name("get_me")
//
// The namespace supplies the prefix. This does not register an additional
// alias for the inferred name.
func (d AccountDefinition[P, R]) Name(name string) AccountDefinition[P, R] { d.name = name; return d }

// Version selects an exact action version, not a component protocol version.
//
//	v2 := def.Version(2)
//
// The default is 1. Zero is invalid. No call falls back to a different
// version, so keep the returned copy for both registration and invocation.
func (d ChatDefinition[P, R]) Version(v uint32) ChatDefinition[P, R] { d.version = v; return d }

// Version selects an exact action version, not a component protocol version.
//
//	v2 := def.Version(2)
//
// The default is 1. Zero is invalid. No call falls back to a different
// version, so keep the returned copy for both registration and invocation.
func (d AccountDefinition[P, R]) Version(v uint32) AccountDefinition[P, R] { d.version = v; return d }

// Description returns a copy with text for users browsing this action.
//
//	def = def.Description("Read the current conversation")
func (d ChatDefinition[P, R]) Description(text string) ChatDefinition[P, R] {
	d.description = text
	return d
}

// Description returns a copy with text for users browsing this action.
//
//	def = def.Description("Read the current account")
func (d AccountDefinition[P, R]) Description(text string) AccountDefinition[P, R] {
	d.description = text
	return d
}

// Example captures one typed input for discovery and validation.
//
//	def = def.Example(GetGroupInfo{})
//
// The sample is encoded now; registration reports any encoding error.
// Use representative values without real account data or credentials.
func (d ChatDefinition[P, R]) Example(p P) ChatDefinition[P, R] { d.snapshotExample(p); return d }

// Example captures one typed input for discovery and validation.
//
//	def = def.Example(Empty{})
//
// The sample is encoded now; registration reports any encoding error.
// Use representative values without real account data or credentials.
func (d AccountDefinition[P, R]) Example(p P) AccountDefinition[P, R] { d.snapshotExample(p); return d }

// Effect describes the operation and selects its default Agent policy.
//
//	def = def.Effect(action.ReadOnly)
//
// The Agent can use a [ReadOnly] action unless an administrator disables it.
// Other actions, including those without an effect, stay disabled for the
// Agent until an administrator enables them. Calls from plugins are unaffected.
//
// See [Declare and discover an action].
//
// [Declare and discover an action]: https://alonabot.github.io/en/docs/develop/adapter-extensions#declare-and-discover-an-action
func (d ChatDefinition[P, R]) Effect(effect tool.Effect) ChatDefinition[P, R] {
	d.effect = pb.ToolEffect(effect)
	return d
}

// Permission limits which users can have the Agent run this action.
//
//	def = def.Permission(permission.ChatAdmin.Or(permission.Admin))
//
// The default is [permission.Anyone]. Platform permissions such as
// [permission.ChatAdmin] count only for the conversation in which the user
// sent the message. An administrator can add restrictions but cannot remove
// this one. Calls from plugins are unaffected.
//
// See [Declare and discover an action].
//
// [Declare and discover an action]: https://alonabot.github.io/en/docs/develop/adapter-extensions#declare-and-discover-an-action
func (d ChatDefinition[P, R]) Permission(required permission.Permission) ChatDefinition[P, R] {
	d.permission = required
	return d
}

// ChatTypes limits which conversation kinds can discover and execute this action.
//
//	def = def.ChatTypes(message.ChatGroup, message.ChatChannel)
//
// When omitted, Core accepts any conversation type for backward compatibility.
// Calling ChatTypes replaces any previously declared list.
func (d ChatDefinition[P, R]) ChatTypes(types ...message.ChatType) ChatDefinition[P, R] {
	allowed := make([]pb.ChatType, 0, len(types))
	for _, chatType := range types {
		value := pb.ChatType(chatType)
		if !slices.Contains(allowed, value) {
			allowed = append(allowed, value)
		}
	}
	d.chatTypes = allowed
	return d
}

// Effect describes the operation and selects its default Agent policy.
//
//	def = def.Effect(action.ReadOnly)
//
// The Agent can use a [ReadOnly] action unless an administrator disables it.
// Other actions, including those without an effect, stay disabled for the
// Agent until an administrator enables them. Calls from plugins are unaffected.
//
// See [Declare and discover an action].
//
// [Declare and discover an action]: https://alonabot.github.io/en/docs/develop/adapter-extensions#declare-and-discover-an-action
func (d AccountDefinition[P, R]) Effect(effect tool.Effect) AccountDefinition[P, R] {
	d.effect = pb.ToolEffect(effect)
	return d
}

// Permission limits which users can have the Agent run this action.
//
//	def = def.Permission(permission.Admin)
//
// The default is [permission.Anyone]. Platform permissions such as
// [permission.ChatAdmin] count only for the conversation in which the user
// sent the message. An administrator can add restrictions but cannot remove
// this one. Calls from plugins are unaffected.
//
// See [Declare and discover an action].
//
// [Declare and discover an action]: https://alonabot.github.io/en/docs/develop/adapter-extensions#declare-and-discover-an-action
func (d AccountDefinition[P, R]) Permission(required permission.Permission) AccountDefinition[P, R] {
	d.permission = required
	return d
}

// Export returns this definition and a typed call bound to the same copy.
//
//	def, lookup := action.Chat[GetGroupInfo, Group](onebot).Name("get_group_info").Export()
//
// Register def in the adapter and give lookup to clients. Calling Export
// does not register anything. [Definition.CallRaw] distinguishes no body
// from a body that decodes to the zero value.
//
// See [Declare and discover an action].
//
// [Declare and discover an action]: https://alonabot.github.io/en/docs/develop/adapter-extensions#declare-and-discover-an-action
func (d ChatDefinition[P, R]) Export() (ChatDefinition[P, R], func(adapter.Caller, P) (R, error)) {
	return d, d.Call
}

// Export returns this definition and a typed call bound to the same copy.
//
//	def, lookup := action.Account[Empty, User](platform).Name("get_me").Export()
//
// Register def in the adapter and give lookup to clients. Calling Export
// does not register anything. [Definition.CallRaw] distinguishes no body
// from a body that decodes to the zero value.
//
// See [Declare and discover an action].
//
// [Declare and discover an action]: https://alonabot.github.io/en/docs/develop/adapter-extensions#declare-and-discover-an-action
func (d AccountDefinition[P, R]) Export() (AccountDefinition[P, R], func(adapter.Caller, P) (R, error)) {
	return d, d.Call
}

// Handle binds a conversation operation to a method on the selected instance.
//
//	r.Actions(def.Handle((*instance).getGroup))
//
// The target is parsed from the SID checked by Core, not from P.
// The handler always supplies a value, even on error. Use
// [ChatDefinition.HandleResult] if an error can leave the body absent.
// A nil handler makes registration fail before dispatch.
//
// See [Declare and discover an action].
//
// [Declare and discover an action]: https://alonabot.github.io/en/docs/develop/adapter-extensions#declare-and-discover-an-action
func (d ChatDefinition[P, R]) Handle[I adapter.Instance](fn func(I, context.Context, adapter.ChatTarget, P) (R, error)) adapter.ActionBinding[I] {
	if fn == nil {
		return d.HandleResult[I](nil)
	}
	return d.HandleResult(func(i I, ctx context.Context, target adapter.ChatTarget, p P) (*Result[R], error) {
		value, err := fn(i, ctx, target, p)
		return Value(value), err
	})
}

// Handle binds an account operation to a method on the selected instance.
//
//	r.Actions(def.Handle((*instance).getMe))
//
// Core selects the account; the method receives no chat argument.
// The handler always supplies a value, even on error. Use
// [AccountDefinition.HandleResult] if an error can leave the body absent.
// A nil handler makes registration fail before dispatch.
//
// See [Declare and discover an action].
//
// [Declare and discover an action]: https://alonabot.github.io/en/docs/develop/adapter-extensions#declare-and-discover-an-action
func (d AccountDefinition[P, R]) Handle[I adapter.Instance](fn func(I, context.Context, P) (R, error)) adapter.ActionBinding[I] {
	if fn == nil {
		return d.HandleResult[I](nil)
	}
	return d.HandleResult(func(i I, ctx context.Context, p P) (*Result[R], error) {
		value, err := fn(i, ctx, p)
		return Value(value), err
	})
}

// HandleResult binds a conversation method that can retain the original response.
//
//	r.Actions(def.HandleResult((*instance).getGroupResult))
//
// Return nil if the platform sent no body. If Raw is not empty, the SDK
// sends those bytes instead of encoding Value. Return the result even if
// the platform also gave an error. Only safe SDK errors are sent to Core.
//
// See [Declare and discover an action].
//
// [Declare and discover an action]: https://alonabot.github.io/en/docs/develop/adapter-extensions#declare-and-discover-an-action
func (d ChatDefinition[P, R]) HandleResult[I adapter.Instance](fn func(I, context.Context, adapter.ChatTarget, P) (*Result[R], error)) adapter.ActionBinding[I] {
	return registry.BindAction(d.Declaration(), fn == nil, func(i I, ctx context.Context, sid string, p P) (*Result[R], error) {
		target, err := adapter.ParseChatTarget(sid)
		if err != nil {
			return nil, err
		}
		return fn(i, ctx, target, p)
	})
}

// HandleResult binds an account method that can retain the original response.
//
//	r.Actions(def.HandleResult((*instance).getMeResult))
//
// Return nil if the platform sent no body. If Raw is not empty, the SDK
// sends those bytes instead of encoding Value. Return the result even if
// the platform also gave an error. Only safe SDK errors are sent to Core.
//
// See [Declare and discover an action].
//
// [Declare and discover an action]: https://alonabot.github.io/en/docs/develop/adapter-extensions#declare-and-discover-an-action
func (d AccountDefinition[P, R]) HandleResult[I adapter.Instance](fn func(I, context.Context, P) (*Result[R], error)) adapter.ActionBinding[I] {
	return registry.BindAction(d.Declaration(), fn == nil, func(i I, ctx context.Context, _ string, p P) (*Result[R], error) {
		return fn(i, ctx, p)
	})
}
