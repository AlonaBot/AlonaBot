package sdk

import (
	"context"

	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	sendapi "github.com/AlonaBot/AlonaBot/sdk/send"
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

// ReadNodes reads the forward nodes for a session and preserves any partial result.
//
//	nodes, err := sdk.ReadNodes(ctx, session, forward, sdk.Via("bot"))
//
// Among the official adapters, only OneBot 11 supports this query.
//
// Deprecated: Use send.ReadNodes.
func ReadNodes(ctx context.Context, sid string, segment message.ForwardSegment, opts ...sendapi.TargetOption) ([]message.ForwardItem, error) {
	return sendapi.ReadNodes(ctx, sid, segment, opts...)
}
