package registry

import "context"

// RequireCapability checks the current Session's negotiation and returns Unsupported when it lacks the capability.
var RequireCapability func(context.Context, string) error
