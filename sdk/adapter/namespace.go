package adapter

import (
	"encoding/json"
	"strings"

	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// Namespace identifies a single platform without loading its implementation.
type Namespace string

// AdapterID returns the unqualified platform identifier.
func (n Namespace) AdapterID() string { return string(n) }

// Qualify joins a local wire name to this platform, such as onebot11.get_group_info.
func (n Namespace) Qualify(local string) string { return n.AdapterID() + "." + local }

// Caller preserves the identity, cancellation and permissions of the original caller.
type Caller interface {
	CallAction(to, name string, version uint32, params any) (json.RawMessage, error)
}

// Client binds a platform prefix without changing the caller's access.
//
//	client := OneBot11.Client(ctx).To(sid)
//
// See https://alonabot.github.io/en/docs/develop/adapter.
func (n Namespace) Client(c Caller) Client { return Client{platform: n, caller: c} }

// Client is a caller bound to a platform and an optional explicit target.
type Client struct {
	platform Namespace
	caller   Caller
	to       string
}

// To returns an independent client for another SID or account instance.
func (c Client) To(to string) Client { c.to = to; return c }

// CallAction validates the platform before passing the call to the original handler.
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
	ThreadID   string
}

// ParseChatTarget decodes exactly the SID selected by Core for a chat action.
func ParseChatTarget(sid string) (ChatTarget, error) {
	instance, typ, id, thread, err := message.ParseSID(sid)
	if err != nil {
		return ChatTarget{}, err
	}
	return ChatTarget{SID: sid, InstanceID: instance, ChatType: typ, ChatID: id, ThreadID: thread}, nil
}
