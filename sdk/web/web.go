// Package web declares HTTP routes and pages for plugins, subplugins and adapters.
//
// A component registers a [Route] with its HTTP registrar. The SDK owns the
// listener for the component session. Core serves registered routes through
// its shared HTTP endpoint under the package ID. [Auth] selects the credential
// check for a route.
//
// See [Plugin pages and callbacks].
//
// [Plugin pages and callbacks]: https://alonabot.github.io/en/docs/advanced/http
package web

import (
	"net/http"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
)

// Registrar registers HTTP routes for a plugin or an Adapter startup callback.
type Registrar interface {
	registry.HTTPOwner
	HTTP(route Route)
}

// Auth selects the route's authentication mode. Zero uses Core admin session authentication.
// The callback modes are available to plugins and subplugins. Only adapters
// may use [AuthPlatformToken]. Unsupported role and mode combinations fail
// registration.
type Auth int32

const (
	// AuthCoreSession requires a valid Core admin session.
	AuthCoreSession Auth = Auth(pb.HttpAuthMode_HTTP_AUTH_MODE_CORE_SESSION)
	// AuthCallbackState leaves public callback state validation to the component.
	AuthCallbackState Auth = Auth(pb.HttpAuthMode_HTTP_AUTH_MODE_CALLBACK_STATE)
	// AuthCallbackSignature leaves public callback signature validation to the component.
	AuthCallbackSignature Auth = Auth(pb.HttpAuthMode_HTTP_AUTH_MODE_CALLBACK_SIGNATURE)
	// AuthCallbackNonce leaves public callback nonce validation to the component.
	AuthCallbackNonce Auth = Auth(pb.HttpAuthMode_HTTP_AUTH_MODE_CALLBACK_NONCE)
	// AuthPlatformToken lets the adapter check the platform credential forwarded by Core.
	AuthPlatformToken Auth = Auth(pb.HttpAuthMode_HTTP_AUTH_MODE_PLATFORM_TOKEN)
	// AuthStatic declares a public GET or HEAD route.
	AuthStatic Auth = Auth(pb.HttpAuthMode_HTTP_AUTH_MODE_STATIC)
)

// PagePurpose classifies a page. An empty value means a regular page.
type PagePurpose string

// PageInstanceConfig classifies an adapter's account setup page.
// An adapter may register at most one. The route must use GET, have a
// nonblank PageTitle and use [AuthCoreSession] (also the zero-value default).
const PageInstanceConfig PagePurpose = registry.PageInstanceConfig

// Route describes an HTTP handler and optional page metadata.
type Route struct {
	Method      string // Uppercase HTTP method. Register GET and HEAD separately.
	Path        string // Component-relative path starting with /. A trailing slash allows prefix matches.
	Handler     http.Handler
	Auth        Auth
	PageTitle   string // Nonempty titles appear in the page catalog and serve as the English fallback.
	PagePurpose PagePurpose
}

// AdminGrant returns the request's admin grant for management calls, or an empty string when the header is absent.
func AdminGrant(r *http.Request) string { return r.Header.Get(wire.HeaderAdminGrant) }
