package sdk

import (
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// ReadNodes 沿当前 Handler 的可信父调用查询当前会话中的节点。
func (c *invocation) ReadNodes(segment message.ForwardSegment) ([]message.ForwardItem, error) {
	if !c.active.Load() {
		return nil, errcode.FailedPrecondition.New("handler context has expired")
	}
	if c.target() == nil {
		return nil, errcode.NoDefaultTarget.New("no default target")
	}
	return registry.CallReadNodes(c.ctx, nil, c.target(), segment, c.inbound)
}
