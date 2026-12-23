// Package web declares HTTP routes and pages for plugins, subplugins and adapters.
//
// A component starts registration with its [Registrar]. The SDK owns the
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
	// HTTP starts a route on the component's URL prefix.
	//
	//	routes.HTTP(http.MethodGet, "/health").Handle(health)
	//
	// Use a standard uppercase method and a canonical path starting with /.
	// A trailing slash enables prefix matching. Register GET and HEAD separately.
	// Startup reports invalid routes. Registration panics after it closes.
	//
	// See [Plugin pages and callbacks].
	HTTP(method, path string) *RouteBuilder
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

// RouteBuilder collects metadata and binds a handler for one HTTP route.
// Start a declaration with the component's HTTP method.
type RouteBuilder registry.HTTPRegistration

// Auth selects the authentication mode for the route.
//
//	p.HTTP(http.MethodGet, "/assets/").Auth(web.AuthStatic).
//		Handle(http.StripPrefix("/assets/", http.FileServerFS(assets)))
//
// Omit this setting to require a Core admin session. See [Plugin pages and callbacks].
func (b *RouteBuilder) Auth(auth Auth) *RouteBuilder {
	(*registry.HTTPRegistration)(b).Configure(func(route *registry.HTTPRoute) {
		route.Auth = pb.HttpAuthMode(auth)
	})
	return b
}

// PageTitle adds the route to the page catalog with an English fallback title.
//
//	p.HTTP(http.MethodGet, "/settings").PageTitle("Ticket settings").
//		Handle(http.HandlerFunc(serveSettings))
//
// An empty title keeps the route out of the catalog. See [Plugin pages and callbacks].
func (b *RouteBuilder) PageTitle(title string) *RouteBuilder {
	(*registry.HTTPRegistration)(b).Configure(func(route *registry.HTTPRoute) {
		route.PageTitle = title
	})
	return b
}

// PageIcon sets the page's icon in the WebUI navigation from SVG source.
//
//	//go:embed tickets.svg
//	var ticketsIcon string
//
//	p.HTTP(http.MethodGet, "/tickets").PageTitle("Tickets").PageIcon(ticketsIcon).
//		Handle(http.HandlerFunc(serveTickets))
//
// WebUI uses only the shape and paints it in the theme color, so draw on a transparent
// background. The root element must be svg with xmlns="http://www.w3.org/2000/svg".
// Startup rejects malformed SVG. Pages without an icon use the default one.
func (b *RouteBuilder) PageIcon(svg string) *RouteBuilder {
	(*registry.HTTPRegistration)(b).Configure(func(route *registry.HTTPRoute) {
		route.PageIcon = svg
	})
	return b
}

// PagePurpose classifies an adapter's page, for example as its account configuration page.
//
//	routes.HTTP(http.MethodGet, "/accounts").PageTitle("Accounts").
//		PagePurpose(web.PageInstanceConfig).Handle(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
//			if _, err := w.Write([]byte("<h1>Accounts</h1>")); err != nil {
//				slog.Error("The accounts page could not be sent.", "error", err)
//			}
//		}))
//
// Startup checks the role, method, title, and authentication. See [PageInstanceConfig]
// and [Plugin pages and callbacks].
func (b *RouteBuilder) PagePurpose(purpose PagePurpose) *RouteBuilder {
	(*registry.HTTPRegistration)(b).Configure(func(route *registry.HTTPRoute) {
		route.PagePurpose = string(purpose)
	})
	return b
}

// Handle binds the HTTP handler and ends registration.
//
//	p.HTTP(http.MethodPost, "/webhook").Auth(web.AuthCallbackSignature).
//		Handle(http.HandlerFunc(verifyAndAcceptWebhook))
//
// Startup rejects a missing, nil or repeated handler and changes after Handle,
// naming the route's method and path.
// See [Plugin pages and callbacks].
func (b *RouteBuilder) Handle(handler http.Handler) {
	(*registry.HTTPRegistration)(b).Handle(handler)
}

// AdminGrant returns the request's admin grant for management calls, or an empty string when the header is absent.
func AdminGrant(r *http.Request) string { return r.Header.Get(wire.HeaderAdminGrant) }
