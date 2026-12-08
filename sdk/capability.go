package sdk

import (
	"context"

	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
)

// init connects SDK clients to the current Session's capability check.
func init() { registry.RequireCapability = requireCapability }

// requireCapability requires an active Session that negotiated version 1 of name.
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
