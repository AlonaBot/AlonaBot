// Package adapterhttp collects an adapter's HTTP route declarations for either SDK runtime.
package adapterhttp

import (
	"fmt"

	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/AlonaBot/AlonaBot/sdk/web"
)

type registrar struct{ *registry.HTTPState }

// Collect freezes the routes registered by owner and reports any registration errors.
func Collect(owner any) ([]registry.HTTPRoute, error) {
	adapter, ok := owner.(interface{ RegisterHTTP(web.Registrar) })
	if !ok {
		return nil, nil
	}

	routes := &registrar{registry.NewAdapterHTTPState()}
	adapter.RegisterHTTP(routes)
	registry.FreezeHTTP(routes)
	collected, err := registry.CollectHTTP(routes)
	if err != nil {
		return nil, fmt.Errorf("invalid adapter HTTP registration: %w", err)
	}
	return collected, nil
}

// HTTP starts registering a route during the adapter callback. Registration after the callback panics.
func (r *registrar) HTTP(method, path string) *web.RouteBuilder {
	return (*web.RouteBuilder)(registry.RegisterHTTP(r, method, path))
}
