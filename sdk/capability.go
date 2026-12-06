package sdk

import (
	"context"

	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
)

// init 将根 SDK 的协议能力门禁绑定给分类客户端。
func init() { registry.RequireCapability = requireCapability }

// requireCapability 要求所属 Session 已就绪且协商出指定的 v1 能力。
func requireCapability(ctx context.Context, name string) error {
	if _, err := currentSession(ctx); err != nil {
		return err
	}
	a := componentFor(ctx).active.Load()
	for _, capability := range a.ack.GetCapabilityIntersection() {
		if capability.GetName() == name && capability.GetVersion() == 1 {
			return nil
		}
	}
	return errcode.Unsupported.Errorf("protocol capability %s@1 is not negotiated", name)
}
