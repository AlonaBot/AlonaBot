package sdk

// ProfileID returns the Core-selected profile identifier for this callback.
//
//	profile := ctx.ProfileID()
//
// An empty identifier represents the default profile or a call with no profile
// binding. It is a view of this invocation, not a current grant to act on this
// or another target. A caller can use it to scope retained state, but must still
// go through Core to discover and execute actions.
//
// See [Context by callback](https://alonabot.github.io/en/docs/tutorial/messages#context-by-callback).
func (c callContext) ProfileID() string { return c.call.profileID }
