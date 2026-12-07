// Package send 通过组件 Session 独立执行消息操作，保留取消、期限及部分结果。
// Handler 的 Context 方法沿可信父调用执行；本包函数始终发起独立调用。
package send

import (
	"context"

	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// Option configures a message send.
type Option = registry.SendOption

// TargetOption selects an adapter instance for a send, platform action, or query.
type TargetOption = registry.TargetOption

// Via selects the adapter instance. An empty ID uses the default instance.
//
//	result, err := send.Send(ctx, session, message.Text("hello"), send.Via("bot"))
func Via(instanceID string) TargetOption { return registry.Via(instanceID) }

// RequireOriginalSegmentIndexes requires receipts to identify the original segments.
//
//	result, err := send.Send(ctx, session, chain, send.RequireOriginalSegmentIndexes())
//
// Core rejects the send before dispatch when a BeforeSend hook changes the chain.
func RequireOriginalSegmentIndexes() Option { return registry.OriginalSegmentIndexes{} }

// Send 独立发送到指定会话，保留部分成功与错误。
func Send(ctx context.Context, sid string, content message.Content, opts ...Option) (*message.SendResult, error) {
	return registry.Send(ctx, sid, content, opts...)
}

// SendText 独立发送文本并丢弃发送回执。
func SendText(ctx context.Context, sid, text string, opts ...Option) error {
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

// ReadNodes reads the forward nodes for a session and preserves any partial result.
//
//	nodes, err := send.ReadNodes(ctx, session, forward, send.Via("bot"))
//
// Among the official adapters, only OneBot 11 supports this query.
func ReadNodes(ctx context.Context, sid string, segment message.ForwardSegment, opts ...TargetOption) ([]message.ForwardItem, error) {
	return registry.ReadNodes(ctx, sid, segment, opts...)
}

// DescribeMessage reads the outbound formats supported by the target instance.
//
//	description, err := send.DescribeMessage(ctx, session, send.Via("bot"))
func DescribeMessage(ctx context.Context, to string, opts ...TargetOption) (*message.OutboundDescription, error) {
	return registry.DescribeMessage(ctx, to, opts...)
}

// CheckMessage checks a message against the target's capabilities and preserves its status on failure.
//
//	status, err := send.CheckMessage(ctx, session, message.Text("hello"), send.Via("bot"))
func CheckMessage(ctx context.Context, to string, content message.Content, opts ...TargetOption) (message.SupportStatus, error) {
	return registry.CheckMessage(ctx, to, content, opts...)
}
