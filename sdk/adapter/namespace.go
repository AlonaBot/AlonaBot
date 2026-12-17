package adapter

import (
	"encoding/json"
	"strings"

	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// Namespace identifies a platform without importing its implementation.
// Use one constant in the shared definition package. Local action names
// do not include the prefix; [Namespace.Qualify] adds it exactly once.
type Namespace string

// AdapterID returns the unqualified platform identifier.
func (n Namespace) AdapterID() string { return string(n) }

// Qualify prepends the platform ID and a dot to an unqualified local name.
//
//	name := onebot.Qualify("get_group_info")
//
// It neither validates nor strips an existing prefix.
func (n Namespace) Qualify(local string) string { return n.AdapterID() + "." + local }

// Caller preserves the identity, cancellation and permissions of the original caller.
type Caller interface {
	CallAction(to, name string, version uint32, params any) (json.RawMessage, error)
}

// Client binds the platform prefix to the supplied caller.
//
//	client := onebot.Client(ctx).To(sid)
//
// The caller retains its identity and deadline. This does not start an
// account, fetch a catalog or confer access to the selected target.
//
// See [Declare and discover an action].
//
// [Declare and discover an action]: https://alonabot.github.io/en/docs/develop/adapter#declare-and-discover-an-action
func (n Namespace) Client(c Caller) Client { return Client{platform: n, caller: c} }

// Client is a caller bound to a platform and an optional explicit target.
type Client struct {
	platform Namespace
	caller   Caller
	to       string
}

// To returns a copy bound to a conversation SID or an instance name.
//
//	selected := client.To(sid)
//
// An empty to clears the override so the underlying caller selects the
// target. The original client remains unchanged.
//
// See [Declare and discover an action].
//
// [Declare and discover an action]: https://alonabot.github.io/en/docs/develop/adapter#declare-and-discover-an-action
func (c Client) To(to string) Client { c.to = to; return c }

// CallAction invokes a qualified name on this client's platform.
//
//	body, err := client.CallAction("", name, 1, params)
//
// An explicit to overrides [Client.To] for this call only. A mismatched
// platform prefix returns [errcode.InvalidArgument] before delegation.
// The underlying caller can return a partial body alongside an error.
//
// See [Declare and discover an action].
//
// [Declare and discover an action]: https://alonabot.github.io/en/docs/develop/adapter#declare-and-discover-an-action
func (c Client) CallAction(to, name string, version uint32, params any) (json.RawMessage, error) {
	if !strings.HasPrefix(name, string(c.platform)+".") {
		return nil, errcode.InvalidArgument.New("action does not belong to the selected platform")
	}
	if to == "" {
		to = c.to
	}
	return c.caller.CallAction(to, name, version, params)
}

// ChatTarget retains the account's SID and topic without mixing them into platform parameters.
type ChatTarget struct {
	SID        string
	InstanceID string
	ChatType   message.ChatType
	ChatID     string
	ThreadID   string // Empty for conversations without a topic.
}

// ParseChatTarget decodes a conversation SID without consulting the platform.
//
//	target, err := adapter.ParseChatTarget(sid)
//
// An invalid SID returns a zero target and an error. Successful parsing
// does not authorize access; action handlers receive the target already
// verified by Core.
//
// See [Declare and discover an action].
//
// [Declare and discover an action]: https://alonabot.github.io/en/docs/develop/adapter#declare-and-discover-an-action
func ParseChatTarget(sid string) (ChatTarget, error) {
	instance, typ, id, thread, err := message.ParseSID(sid)
	if err != nil {
		return ChatTarget{}, err
	}
	return ChatTarget{SID: sid, InstanceID: instance, ChatType: typ, ChatID: id, ThreadID: thread}, nil
}
