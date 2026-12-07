package sdk

import (
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// Delete 撤回同一会话和实例的消息，关联当前 Handler 的父调用与期限。
func (c *invocation) Delete(refs ...string) (*message.DeleteResult, error) {
	if !c.active.Load() {
		return nil, errcode.FailedPrecondition.New("handler context has expired")
	}
	return registry.CallDelete(c.ctx, refs, c.inbound)
}
