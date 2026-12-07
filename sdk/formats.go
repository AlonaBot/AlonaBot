package sdk

import (
	"context"

	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	sendapi "github.com/AlonaBot/AlonaBot/sdk/send"
)

// DescribeMessage reads the outbound formats supported by the target instance.
//
//	description, err := sdk.DescribeMessage(ctx, session, sdk.Via("bot"))
//
// Deprecated: Use send.DescribeMessage.
func DescribeMessage(ctx context.Context, to string, opts ...sendapi.TargetOption) (*message.OutboundDescription, error) {
	return sendapi.DescribeMessage(ctx, to, opts...)
}

// DescribeMessage reads formats using the current handler’s permissions.
func (c *invocation) DescribeMessage(to string, opts ...sendapi.TargetOption) (*message.OutboundDescription, error) {
	if !c.active.Load() {
		return nil, errcode.FailedPrecondition.New("handler context has expired")
	}
	target, err := registry.MessageTarget(to, opts)
	if err != nil {
		return nil, err
	}
	return registry.CallDescribeMessage(c.ctx, target, c.inbound)
}

// CheckMessage checks a message against the target's capabilities and preserves its status on failure.
//
//	status, err := sdk.CheckMessage(ctx, session, message.Text("hello"), sdk.Via("bot"))
//
// Deprecated: Use send.CheckMessage.
func CheckMessage(ctx context.Context, to string, content message.Content, opts ...sendapi.TargetOption) (message.SupportStatus, error) {
	return sendapi.CheckMessage(ctx, to, content, opts...)
}

// CheckMessage checks capabilities using the current handler’s permissions.
func (c *invocation) CheckMessage(to string, content message.Content, opts ...sendapi.TargetOption) (message.SupportStatus, error) {
	if !c.active.Load() {
		return message.SupportUnknown, errcode.FailedPrecondition.New("handler context has expired")
	}
	target, err := registry.MessageTarget(to, opts)
	if err != nil {
		return message.SupportUnknown, err
	}
	return registry.CallCheckMessage(c.ctx, target, content, c.inbound)
}
