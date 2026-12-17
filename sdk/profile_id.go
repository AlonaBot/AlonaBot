package sdk

// ProfileID returns the trusted profile selected for this callback, or an empty
// string when the callback is not bound to a profile. Do not use it for authorization.
//
//	profile := ctx.ProfileID()
//
// See [Context by callback](https://alonabot.github.io/en/docs/tutorial/messages#context-by-callback).
func (c callContext) ProfileID() string { return c.call.profileID }
