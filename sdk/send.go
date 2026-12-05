package sdk

import (
	"context"

	"github.com/AlonaBot/AlonaBot/sdk/message"
	sendapi "github.com/AlonaBot/AlonaBot/sdk/send"
)

// Send 通过已激活的 Session 独立发送到指定会话，opts 接受 Via 和 RequireOriginalSegmentIndexes。
//
// Deprecated: 使用 send.Send。
func Send(ctx context.Context, sid string, m message.Content, opts ...sendapi.Option) (*message.SendResult, error) {
	return sendapi.Send(ctx, sid, m, opts...)
}

// SendText 独立发送一段文本，并丢弃发送回执。
//
// Deprecated: 使用 send.SendText。
func SendText(ctx context.Context, sid, text string, opts ...sendapi.Option) error {
	return sendapi.SendText(ctx, sid, text, opts...)
}
