package sdk

import (
	"context"

	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	sendapi "github.com/AlonaBot/AlonaBot/sdk/send"
)

// DescribeMessage 经已激活 Session 查询目标实例，opts 只接受 Via。
//
// Deprecated: 使用 send.DescribeMessage。
func DescribeMessage(ctx context.Context, to string, opts ...sendapi.Option) (*message.OutboundDescription, error) {
	return sendapi.DescribeMessage(ctx, to, opts...)
}

// DescribeMessage 沿当前 Handler 的可信父调用查询目标实例。
func (c *invocation) DescribeMessage(to string, opts ...sendapi.Option) (*message.OutboundDescription, error) {
	if !c.active.Load() {
		return nil, errcode.FailedPrecondition.New("handler context has expired")
	}
	target, err := registry.MessageTarget(to, opts)
	if err != nil {
		return nil, err
	}
	return registry.CallDescribeMessage(c.ctx, target, c.inbound)
}

// CheckMessage 经已激活 Session 只读预检目标消息，保留状态及错误，opts 只接受 Via。
//
// Deprecated: 使用 send.CheckMessage。
func CheckMessage(ctx context.Context, to string, content message.Content, opts ...sendapi.Option) (message.SupportStatus, error) {
	return sendapi.CheckMessage(ctx, to, content, opts...)
}

// CheckMessage 沿当前 Handler 的可信父调用只读预检消息，保留原会话回复许可。
func (c *invocation) CheckMessage(to string, content message.Content, opts ...sendapi.Option) (message.SupportStatus, error) {
	if !c.active.Load() {
		return message.SupportUnknown, errcode.FailedPrecondition.New("handler context has expired")
	}
	target, err := registry.MessageTarget(to, opts)
	if err != nil {
		return message.SupportUnknown, err
	}
	return registry.CallCheckMessage(c.ctx, target, content, c.inbound)
}
