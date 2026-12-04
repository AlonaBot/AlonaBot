// Package send 通过组件 Session 独立执行消息操作，保留取消、期限及部分结果。
// Handler 的 Context 方法沿可信父调用执行；本包函数始终发起独立调用。
package send

import (
	"context"

	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// Option 调整消息发送；平台动作和只读消息查询只接受 Via。
type Option = registry.SendOption

// Via 指定消息发送或平台动作的机器人实例。
func Via(instanceID string) Option { return func(o *registry.SendOptions) { o.Via = instanceID } }

// RequireOriginalSegmentIndexes 要求回执关联调用方原始片段。
// 仅适用于 Send、SendTo 和 SendText；BeforeSend 非等值改链时，Core 在平台副作用前拒绝。
func RequireOriginalSegmentIndexes() Option {
	return func(o *registry.SendOptions) { o.RequireOriginalSegmentIndexes = true }
}

// Send 独立发送到指定会话，保留部分成功与错误。
func Send(ctx context.Context, sid string, content message.Content, opts ...Option) (*message.SendResult, error) {
	return registry.Send(ctx, sid, content, opts...)
}

// SendText 独立发送文本并丢弃发送回执。
func SendText(ctx context.Context, sid, text string, opts ...Option) error {
	_, err := Send(ctx, sid, message.Text(text), opts...)
	return err
}

// Edit 独立编辑句柄所指的消息。
func Edit(ctx context.Context, ref string, content message.Content) (*message.SendResult, error) {
	return registry.Edit(ctx, ref, content)
}

// Delete 独立撤回消息，保留逐项结果与错误。
func Delete(ctx context.Context, refs ...string) (*message.DeleteResult, error) {
	return registry.Delete(ctx, refs...)
}

// ReadNodes 独立查询指定会话的节点，Via 选择实例。
func ReadNodes(ctx context.Context, sid string, segment message.ForwardSegment, opts ...Option) ([]message.ForwardItem, error) {
	return registry.ReadNodes(ctx, sid, segment, opts...)
}

// DescribeMessage 独立查询目标实例的出站格式。
func DescribeMessage(ctx context.Context, to string, opts ...Option) (*message.OutboundDescription, error) {
	return registry.DescribeMessage(ctx, to, opts...)
}

// CheckMessage 独立预检目标消息，保留状态与错误。
func CheckMessage(ctx context.Context, to string, content message.Content, opts ...Option) (message.SupportStatus, error) {
	return registry.CheckMessage(ctx, to, content, opts...)
}
