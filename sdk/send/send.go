// Package send delivers and manages messages through the component's Session.
// The package functions start independent calls and preserve deadlines and partial results.
//
// See [Send to another session].
//
// [Send to another session]: https://alonabot.github.io/en/docs/advanced/messaging#send-to-another-session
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
// The zero value sends content directly. Mention, Quote and ReplyConfig require
// the handler's default target. ForwardThreshold is a nonnegative count of
// Unicode code points. Zero supplies no explicit threshold. With ReplyConfig,
// explicit Mention, Quote and Prefix decorate only the call's first configured
// reply, while ForwardThreshold applies to each message. With
// KeepSegmentIndexes, Core returns [errcode.FailedPrecondition] if any
// BeforeSend hook changes the chain after normalization, even if the original
// segment indexes are unchanged.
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
// Send a scheduled update and retain its confirmed references.
//
//	receipt, err := send.Send(ctx, session, message.Text("Import complete."))
//	if err != nil {
//		return err
//	}
//	recordDelivery(receipt)
//	return nil
//
// Preserve your segment indexes when tracking individual parts of a multipart delivery.
//
//	receipt, err := send.Send(ctx, session, parts, send.Options{KeepSegmentIndexes: true})
//	if receipt != nil {
//		recordDelivery(receipt)
//	}
//	return err
//
// Use an explicit chat SID and an active component context. Core checks the
// plugin's independent send permission. An invalid SID, empty message or more
// than one options value returns [errcode.InvalidArgument]. For decorations
// tied to the current chat, use the handler's Send.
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
// [Send] describes the target and options. Use [Send] if you need the receipt.
func SendText(ctx context.Context, sid, text string, opts ...Options) error {
	_, err := Send(ctx, sid, message.Text(text), opts...)
	return err
}

// Edit updates the message identified by ref and preserves any partial result.
//
//	result, err := send.Edit(ctx, ref, message.Text("updated"))
//
// Use a confirmed reference from [message.SendResult.Ref] or [message.Event.Ref]
// and a context for an active component. Edit starts an independent call.
// Without send permission for the target, Core returns [errcode.PermissionDenied].
//
// Supply exactly one text or extension segment, plus an optional button segment.
// Core renders supported Markdown to text before checking this combination.
// A malformed ref or invalid segment combination returns [errcode.InvalidArgument].
// Core returns [errcode.Unsupported] if the instance lacks either the editing
// capability or its implementation.
// Among the official adapters, only Telegram supports editing.
func Edit(ctx context.Context, ref string, content message.Content) (*message.SendResult, error) {
	return registry.Edit(ctx, ref, content)
}

// Delete retracts the referenced messages and preserves per-message results.
//
//	result, err := send.Delete(ctx, ref)
//
// Supply 1 to 100 references, each with an adapter instance. All references
// must have the same full SID, including any topic. An invalid reference or
// mixed SID returns [errcode.InvalidArgument]. Results preserve input order
// and duplicates. Telegram and OneBot 11 support deletion.
func Delete(ctx context.Context, refs ...string) (*message.DeleteResult, error) {
	return registry.Delete(ctx, refs...)
}

// GetMessageFormats queries the outbound formats declared for the target chat.
//
//	description, err := send.GetMessageFormats(ctx, session)
//
// Pass a valid SID with an adapter instance and a context for an active
// component. A malformed SID returns [errcode.InvalidArgument], and an
// inactive Session returns [errcode.FailedPrecondition]. The query is
// independent of the handler. Core returns [errcode.PermissionDenied] when
// the plugin lacks send permission for the target.
//
// [message.OutboundDescription] includes extensions and combination rules and
// marks undeclared standard formats as [message.SupportUnknown]. The adapter
// can return a description and an error together.
func GetMessageFormats(ctx context.Context, sid string) (*message.OutboundDescription, error) {
	return registry.GetMessageFormats(ctx, sid)
}
