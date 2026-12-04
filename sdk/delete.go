package sdk

import (
	"context"

	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	sendapi "github.com/AlonaBot/AlonaBot/sdk/send"
)

// Delete 撤回同一会话和实例的消息，关联当前 Handler 的父调用与期限。
func (c *invocation) Delete(refs ...string) (*message.DeleteResult, error) {
	if !c.active.Load() {
		return nil, errcode.FailedPrecondition.New("handler context has expired")
	}
	return registry.CallDelete(c.ctx, refs, c.inbound)
}

// Delete 通过已激活的 Session 独立撤回句柄所指的消息。
//
// Deprecated: 使用 send.Delete。
func Delete(ctx context.Context, refs ...string) (*message.DeleteResult, error) {
	return sendapi.Delete(ctx, refs...)
}
