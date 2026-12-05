package sdk

import (
	"context"

	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	sendapi "github.com/AlonaBot/AlonaBot/sdk/send"
)

// Edit 编辑句柄所指的消息，关联当前 Handler 的父调用。
func (c *invocation) Edit(ref string, m message.Content) (*message.SendResult, error) {
	if !c.active.Load() {
		return nil, errcode.FailedPrecondition.New("handler context has expired")
	}
	return registry.CallEdit(c.ctx, ref, m, c.inbound)
}

// Edit 通过已激活的 Session 独立编辑句柄所指的消息。
//
// Deprecated: 使用 send.Edit。
func Edit(ctx context.Context, ref string, m message.Content) (*message.SendResult, error) {
	return sendapi.Edit(ctx, ref, m)
}
