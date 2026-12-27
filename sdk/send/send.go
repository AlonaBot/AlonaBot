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
// The zero value sends content directly. Mention, Quote, ReplyConfig and ForwardConfig
// require the handler's default target. ForwardConfig uses the platform's long
// message threshold. ReplyConfig also applies automatic decorations to the first
// configured command reply. For that mode, explicit Mention, Quote and Prefix
// apply only to the first command reply. ForwardThreshold overrides the platform
// threshold when positive and counts Unicode code points. Negative values are invalid.
// With KeepSegmentIndexes, Core returns [errcode.FailedPrecondition] if any
// BeforeSend hook changes the chain after normalization, even if the original
// segment indexes are unchanged.
type Options struct {
	Mention            bool
	Quote              bool
	Prefix             string
	ForwardThreshold   int
	ReplyConfig        bool
	ForwardConfig      bool
	KeepSegmentIndexes bool
}

// To delivers content to sid and preserves an available receipt with any error.
//
// Send a scheduled update and retain its confirmed references.
//
//	receipt, err := send.To(ctx, session, message.Text("Import complete."))
//	if err != nil {
//		return err
//	}
//	recordDelivery(receipt)
//	return nil
//
// Preserve your segment indexes when tracking individual parts of a multipart delivery.
//
//	receipt, err := send.To(ctx, session, parts, send.Options{KeepSegmentIndexes: true})
//	if receipt != nil {
//		recordDelivery(receipt)
//	}
//	return err
//
// Use an explicit chat SID and an active component context. Core checks the
// plugin's independent send permission. An invalid SID, empty message or more
// than one options value returns [errcode.InvalidArgument]. For decorations
// tied to the current chat, use the handler's Send.
func To(ctx context.Context, sid string, content message.Content, opts ...Options) (*message.SendResult, error) {
	var options Options
	if len(opts) > 1 {
		return nil, errcode.InvalidArgument.New("send accepts at most one options value")
	}
	if len(opts) == 1 {
		options = opts[0]
	}
	return registry.Send(ctx, sid, content, registry.SendOptions(options))
}

// Text delivers plain text and returns the send error.
//
//	err := send.Text(ctx, session, "hello")
//
// [To] describes the target and options. Use [To] if you need the receipt.
func Text(ctx context.Context, sid, text string, opts ...Options) error {
	_, err := To(ctx, sid, message.Text(text), opts...)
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

// MessageFormats queries the outbound formats declared for the target chat.
//
//	description, err := send.MessageFormats(ctx, session)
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
func MessageFormats(ctx context.Context, sid string) (*message.OutboundDescription, error) {
	return registry.MessageFormats(ctx, sid)
}
