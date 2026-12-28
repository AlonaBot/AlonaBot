package sdk

import (
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/AlonaBot/AlonaBot/sdk/web"
)

// HTTP starts registering a route on the plugin's component prefix.
//
// Expose a webhook whose handler verifies the provider's signature.
//
//	p.HTTP(http.MethodPost, "/webhook").Permission(request.Anyone).
//		Handle(http.HandlerFunc(verifyAndAcceptWebhook))
//
// Serve a public asset with a standard HTTP handler.
//
//	p.HTTP(http.MethodGet, "/assets/").Permission(request.Anyone).
//		Handle(http.StripPrefix("/assets/", http.FileServerFS(assets)))
//
// Use a standard uppercase method and a canonical path starting with /.
// A trailing slash enables prefix matching. Use Handle once to complete
// the declaration. Startup reports invalid routes. Registration after
// startup panics.
//
// See [URLs and authentication].
//
// [URLs and authentication]: https://alonabot.github.io/en/docs/advanced/http#urls-authentication-and-admin-grants
func (p *Plugin) HTTP(method, path string) *web.RouteBuilder {
	return (*web.RouteBuilder)(registry.RegisterHTTP(p, method, path))
}

// HTTP starts registering a route on the parent plugin's component prefix.
//
//	sub.HTTP(http.MethodGet, "/health").Handle(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
//		w.WriteHeader(http.StatusNoContent)
//	}))
//
// Startup reports invalid routes. Registration after startup panics.
// See [Plugin.HTTP] for path rules and authentication examples.
func (s *SubPlugin) HTTP(method, path string) *web.RouteBuilder {
	return (*web.RouteBuilder)(registry.RegisterHTTP(s, method, path))
}
