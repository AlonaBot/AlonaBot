package sdk

import (
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// Delete retracts messages through the parent call and returns any available per-message results.
func (c *invocation) Delete(refs ...string) (*message.DeleteResult, error) {
	if !c.active.Load() {
		return nil, errcode.FailedPrecondition.New("handler context has expired")
	}
	return registry.CallDelete(c.ctx, refs, c.inbound)
}
