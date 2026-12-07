// Package send delivers and manages messages through the component's Session.
// The package functions start independent calls and preserve deadlines and partial results.
package send

import (
	"context"

	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// Options specifies explicit message decorations and receipt requirements.
//
//	result, err := c.Send(content, send.Options{Mention: true, Quote: true})
//
// The zero value sends content directly. Mention, Quote, and ReplyConfig require the
// original session. ForwardThreshold counts Unicode code points, and zero disables
// the explicit threshold. KeepSegmentIndexes rejects a BeforeSend rewrite that would
// make the original segment indexes unavailable.
type Options struct {
	Mention            bool
	Quote              bool
	Prefix             string
	ForwardThreshold   int
	ReplyConfig        bool
	KeepSegmentIndexes bool
}

// Send delivers content to sid and preserves an available receipt with any error.
//
//	result, err := send.Send(ctx, session, message.Text("hello"))
//
// Pass at most one options value. Use a handler's Send for reply options.
func Send(ctx context.Context, sid string, content message.Content, opts ...Options) (*message.SendResult, error) {
	var options Options
	if len(opts) > 1 {
		return nil, errcode.InvalidArgument.New("send accepts at most one options value")
	}
	if len(opts) == 1 {
		options = opts[0]
	}
	return registry.Send(ctx, sid, content, registry.SendOptions(options))
}

// SendText delivers plain text and returns the send error.
//
//	err := send.SendText(ctx, session, "hello")
//
// sid and opts use the same policy as Send.
func SendText(ctx context.Context, sid, text string, opts ...Options) error {
	_, err := Send(ctx, sid, message.Text(text), opts...)
	return err
}

// Edit updates the message identified by ref and preserves any partial result.
//
//	result, err := send.Edit(ctx, ref, message.Text("updated"))
//
// Among the official adapters, only Telegram supports editing.
func Edit(ctx context.Context, ref string, content message.Content) (*message.SendResult, error) {
	return registry.Edit(ctx, ref, content)
}

// Delete retracts the referenced messages and preserves per-message results.
//
//	result, err := send.Delete(ctx, ref)
//
// Among the official adapters, Telegram and OneBot 11 support deletion.
func Delete(ctx context.Context, refs ...string) (*message.DeleteResult, error) {
	return registry.Delete(ctx, refs...)
}

// GetMessageFormats queries the outbound formats supported by the target session.
//
//	description, err := send.GetMessageFormats(ctx, session)
//
// The result includes platform extensions and combination rules. The query uses
// the caller's independent send permissions.
func GetMessageFormats(ctx context.Context, sid string) (*message.OutboundDescription, error) {
	return registry.GetMessageFormats(ctx, sid)
}
