package sdk

import (
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	sendapi "github.com/AlonaBot/AlonaBot/sdk/send"
)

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
