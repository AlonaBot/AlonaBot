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

// Delete retracts the referenced messages and preserves per-message results.
//
//	result, err := sdk.Delete(ctx, ref)
//
// Among the official adapters, Telegram and OneBot 11 support deletion.
//
// Deprecated: Use send.Delete.
func Delete(ctx context.Context, refs ...string) (*message.DeleteResult, error) {
	return sendapi.Delete(ctx, refs...)
}
