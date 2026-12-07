package sdk

import (
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/convert"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// getMessageFormats queries the target's formats with the current handler's permissions.
func (c *invocation) getMessageFormats(sid string) (*message.OutboundDescription, error) {
	if !c.active.Load() {
		return nil, errcode.FailedPrecondition.New("handler context has expired")
	}
	target, err := convert.TargetToProto(sid)
	if err != nil {
		return nil, err
	}
	return registry.CallDescribeMessage(c.ctx, target, c.inbound)
}
