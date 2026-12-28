// Package web declares HTTP routes for plugins, subplugins and adapters.
//
// A component starts registration with its [Registrar]. The SDK owns the
// listener for the component session. Core serves registered routes through
// its shared HTTP endpoint under the package ID. [RouteBuilder.Permission] selects the credential
// check for a route.
//
// See [Plugin pages and callbacks].
//
// [Plugin pages and callbacks]: https://alonabot.github.io/en/docs/advanced/http
package web

import (
	"net/http"

	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"github.com/AlonaBot/AlonaBot/sdk/internal/expr"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/AlonaBot/AlonaBot/sdk/permission/request"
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

// RouteBuilder collects metadata and binds a handler for one HTTP route.
// Start a declaration with the component's HTTP method.
type RouteBuilder registry.HTTPRegistration

// Permission sets the request condition. The default is request.OwnPage.
//
//	p.HTTP("GET", "/status").Permission(request.WebUI).Handle(status)
//
// See [Plugin pages and callbacks].
func (b *RouteBuilder) Permission(required request.Condition) *RouteBuilder {
	(*registry.HTTPRegistration)(b).Configure(func(route *registry.HTTPRoute) { route.Permission = expr.RequestTree(required) })
	return b
}

// Handle binds the HTTP handler and ends registration.
//
//	p.HTTP(http.MethodPost, "/webhook").Permission(request.Anyone).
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
