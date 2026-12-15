package sdk

import (
	"encoding/json"

	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
)

// platformAction executes an action with the handler’s parent call and deadline.
func (c *invocation) platformAction(to, name string, version uint32, params any) (json.RawMessage, error) {
	if !c.active.Load() {
		return nil, errcode.FailedPrecondition.New("handler context has expired")
	}
	instance := c.target().GetAdapterInstanceId()
	if instance == "" {
		instance = c.event.GetAdapterInstanceId()
	}
	return registry.CallAction(c.ctx, c.inbound, to, name, version, params, instance)
}
