package sdk

// ProfileID returns the profile Core chose for this callback.
//
//	profile := ctx.ProfileID()
//
// An empty string means the default profile or no profile was assigned.
// Use this ID to keep saved state separate by profile. It does not grant
// permission to discover or execute actions; those requests still go through Core.
//
// See [Context by callback](https://alonabot.github.io/en/docs/tutorial/messages#context-by-callback).
func (c callContext) ProfileID() string { return c.call.profileID }
