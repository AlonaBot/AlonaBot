package sdk

import (
	"strings"

	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/convert"
	"github.com/AlonaBot/AlonaBot/sdk/internal/platformclient"
	"github.com/AlonaBot/AlonaBot/sdk/platform"
)

// Adapter captures the current target or the source of an account event.
//
//	client, err := ctx.Adapter()
//
// The selected identity belongs to the active callback. If there is no
// complete identity, the result is nil with [errcode.NoDefaultTarget].
// After the callback returns, selection fails with [errcode.FailedPrecondition].
//
// See [Declare and discover an action].
//
// [Declare and discover an action]: https://alonabot.github.io/en/docs/develop/adapter-extensions#declare-and-discover-an-action
func (c *invocation) Adapter() (*platform.Client, error) {
	if !c.active.Load() {
		return nil, errcode.FailedPrecondition.New("handler context has expired")
	}
	target := c.target()
	id, instance, account := target.GetAdapterId(), target.GetAdapterInstanceId(), target.GetAccountId()

	if target == nil && c.event != nil {
		id = c.event.GetAdapterId()
		instance = c.event.GetAdapterInstanceId()
		account = c.event.GetAccountId()
	}
	if id == "" || instance == "" || account == "" {
		return nil, errcode.NoDefaultTarget.New("no default adapter identity")
	}
	return (*platform.Client)(platformclient.New(c.ctx, c.inbound, c.active.Load, c.platformAction, id, instance, account, c.Session())), nil
}

// AdapterFor selects a conversation SID or an instance ID for this callback.
//
//	client, err := ctx.AdapterFor("bot:group:42")
//
// An empty to uses the current target, or the current account for an
// account event. A nonempty target is selected locally; this neither
// contacts the adapter nor grants access. [platform.Client.Discover] resolves
// its live platform and account. Use a fresh client for a different target.
//
// An expired callback returns [errcode.FailedPrecondition]. With no default
// identity, an empty to returns [errcode.NoDefaultTarget].
//
// See [Declare and discover an action].
//
// [Declare and discover an action]: https://alonabot.github.io/en/docs/develop/adapter-extensions#declare-and-discover-an-action
func (c messageContext) AdapterFor(to string) (*platform.Client, error) {
	if to == "" {
		return c.call.Adapter()
	}
	if !c.call.active.Load() {
		return nil, errcode.FailedPrecondition.New("handler context has expired")
	}
	instance, session := to, ""

	if strings.ContainsRune(to, ':') {
		target, err := convert.TargetToProto(to)
		if err != nil {
			return nil, err
		}
		instance = target.AdapterInstanceId
		session = to
	}
	return (*platform.Client)(platformclient.New(c.call.ctx, c.call.inbound, c.call.active.Load, c.call.platformAction, "", instance, "", session)), nil
}
