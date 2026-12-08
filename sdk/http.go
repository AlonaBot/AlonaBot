package sdk

import (
	"context"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/AlonaBot/AlonaBot/sdk/web"
)

const httpCapabilityVersion = validate.HTTPListenerVersion

// httpListener serves registered routes for one Session. It starts during preparation
// and accepts authenticated requests once activation opens admission.
type httpListener struct {
	runtime    *componentSession
	routes     []registry.HTTPRoute
	listener   net.Listener
	server     *http.Server
	token      []byte // hex-encoded proxy credential set before Serve starts
	activation atomic.Pointer[activation]
	mu         sync.Mutex // guards hijacked and closing; release before closing connections
	hijacked   map[*httpConnection]struct{}
	closing    bool
	closeOnce  sync.Once
}

// newHTTPListener retains routing state for this Session, or returns nil when there are no routes.
func newHTTPListener(routes []registry.HTTPRoute, runtime *componentSession) *httpListener {
	if len(routes) == 0 {
		return nil
	}
	return &httpListener{routes: routes, runtime: runtime}
}

// start validates the Bootstrap proxy credential and starts the HTTP server on loopback.
func (h *httpListener) start(boot *pb.Bootstrap) error {
	// 1. Require a valid Core credential before opening the listener.
	token := boot.GetHttpProxyAuth().GetToken()
	if len(token) != validate.HTTPProxyTokenBytes {
		return errors.New("bootstrap is missing a valid HTTP proxy credential")
	}

	// 2. Set up the credential and connection tracking before requests can arrive.
	listener, err := wire.ListenLoopback()
	if err != nil {
		return fmt.Errorf("listen plugin HTTP: %w", err)
	}
	h.listener = listener
	h.hijacked = make(map[*httpConnection]struct{})
	h.token = []byte(hex.EncodeToString(token))
	h.server = &http.Server{Handler: http.HandlerFunc(h.serveHTTP), ErrorLog: slog.NewLogLogger(componentLogger(h.runtime.ctx).Handler(), slog.LevelError), ConnState: h.connectionState}
	go func() {
		if err := h.server.Serve(&httpNetworkListener{Listener: listener, owner: h}); err != nil && !errors.Is(err, http.ErrServerClosed) {
			componentLogger(h.runtime.ctx).Error(fmt.Sprintf("The plugin HTTP listener failed: %v", err), "err", err)
		}
	}()
	return nil
}

// report writes the active listener address to r.HttpListener and leaves the other fields unchanged.
func (h *httpListener) report(r *pb.Register) {
	address := h.listener.Addr().(*net.TCPAddr)
	r.HttpListener = &pb.HttpListener{Host: address.IP.String(), Port: uint32(address.Port)}
}

// close drains the HTTP server up to deadline. A listener that never started needs no cleanup.
func (h *httpListener) close(deadline time.Time) {
	if h.server == nil {
		return
	}
	h.closeOnce.Do(func() {
		// 1. Snapshot and close hijacked connections, which http.Server.Shutdown does not own.
		h.mu.Lock()
		h.closing = true
		connections := make([]*httpConnection, 0, len(h.hijacked))
		for conn := range h.hijacked {
			connections = append(connections, conn)
		}
		h.mu.Unlock()
		for _, conn := range connections {
			_ = conn.Close()
		}

		// 2. Drain ordinary requests within the stop budget, then force close on shutdown error.
		ctx, cancel := context.WithDeadline(h.runtime.ctx, deadline)
		defer cancel()
		if err := h.server.Shutdown(ctx); err != nil {
			componentLogger(h.runtime.ctx).Error(fmt.Sprintf("Failed to stop the plugin HTTP listener: %v", err), "err", err)
			if closeErr := h.server.Close(); closeErr != nil {
				componentLogger(h.runtime.ctx).Error(fmt.Sprintf("Failed to close the plugin HTTP connections: %v", closeErr), "err", closeErr)
			}
		}
	})
}

// serveHTTP authenticates the proxy, checks Session admission and dispatches the uncleaned request path.
func (h *httpListener) serveHTTP(w http.ResponseWriter, r *http.Request) {
	// 1. Check the caller's credential before exposing route or readiness information.
	if subtle.ConstantTimeCompare([]byte(r.Header.Get(wire.HeaderProxyAuth)), h.token) != 1 {
		http.Error(w, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)
		return
	}
	a := h.activation.Load()
	if a == nil {
		http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
		return
	}
	// Wait for readiness publication if Core can already see ACTIVATED.
	a.readyMu.Lock()
	ready := a.ready.Load() && !a.stopping.Load()
	select {
	case <-a.sess.Done():
		ready = false
	default:
	}
	a.readyMu.Unlock()
	if !ready {
		http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
		return
	}

	// 2. Match the method and prefer the longest exact path or slash-terminated prefix, as Core does.
	var selected *registry.HTTPRoute
	pathExists := false
	for i := range h.routes {
		candidate := &h.routes[i]
		if r.URL.Path != candidate.Path && (!strings.HasSuffix(candidate.Path, "/") || !strings.HasPrefix(r.URL.Path, candidate.Path)) {
			continue
		}
		pathExists = true
		if r.Method == candidate.Method && (selected == nil || len(candidate.Path) > len(selected.Path)) {
			selected = candidate
		}
	}
	if selected == nil {
		if pathExists {
			http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
		} else {
			http.NotFound(w, r)
		}
		return
	}

	// 3. Track the callback and strip the internal credential before passing the request to user code.
	if !h.runtime.beginCallback() {
		http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
		return
	}
	defer h.runtime.callbacks.Done()
	r.Header.Del(wire.HeaderProxyAuth)
	selected.Handler.ServeHTTP(w, r.WithContext(a.l.runtime.context(r.Context())))
}

// appendHTTPRoutes appends the registered routes to r.Routes, deriving the public flag from each auth mode.
func appendHTTPRoutes(r *pb.Register, routes []registry.HTTPRoute) {
	for _, route := range routes {
		r.Routes = append(r.Routes, &pb.RouteDescriptor{
			RouteId:        "http." + route.Method + "." + hex.EncodeToString([]byte(route.Path)),
			Kind:           pb.RouteKind_ROUTE_KIND_HTTP,
			DefaultEnabled: true,
			PageTitle:      route.PageTitle,
			PagePurpose:    route.PagePurpose,
			Spec:           &pb.RouteDescriptor_Http{Http: &pb.HttpRouteSpec{Method: route.Method, Path: route.Path, IsPublic: route.Auth != pb.HttpAuthMode_HTTP_AUTH_MODE_CORE_SESSION, AuthMode: route.Auth}},
		})
	}
}

// httpOffer returns the HELLO capabilities and requires HTTP support when routes need a listener.
func httpOffer(l launch) (supported, required []*pb.ProtocolCapability) {
	supported = append([]*pb.ProtocolCapability(nil), sdkOffer.Supported...)
	required = append([]*pb.ProtocolCapability(nil), sdkOffer.Required...)
	if l.http != nil {
		capability := &pb.ProtocolCapability{Name: wire.CapabilityHTTPListener, Version: httpCapabilityVersion}
		supported = append(supported, capability)
		required = append(required, capability)
	}
	return supported, required
}

// httpNetworkListener wraps accepted connections so closing a hijacked connection releases its entry.
type httpNetworkListener struct {
	net.Listener
	owner *httpListener
}

// Accept wraps a successful connection for hijack tracking and returns listener errors unchanged.
func (l *httpNetworkListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return &httpConnection{Conn: conn, owner: l.owner}, nil
}

// httpConnection removes itself from the listener's hijacked connections when closed.
type httpConnection struct {
	net.Conn
	owner *httpListener
}

// Close removes the hijack entry and returns the underlying connection's close error.
func (c *httpConnection) Close() error {
	c.owner.mu.Lock()
	delete(c.owner.hijacked, c)
	c.owner.mu.Unlock()
	return c.Conn.Close()
}

// connectionState tracks hijacked connections and closes those handed off after shutdown starts.
func (h *httpListener) connectionState(conn net.Conn, state http.ConnState) {
	if state != http.StateHijacked {
		return
	}
	tracked := conn.(*httpConnection)
	h.mu.Lock()
	closing := h.closing
	if !closing {
		h.hijacked[tracked] = struct{}{}
	}
	h.mu.Unlock()
	if closing {
		_ = tracked.Close() // This hijack completed after the shutdown snapshot.
	}
}

// activate publishes the Session's admission state for HTTP requests.
func (h *httpListener) activate(a *activation) { h.activation.Store(a) }

// HTTP registers a route on the plugin's component prefix.
//
// Add an admin page to the page catalog.
//
//	p.HTTP(web.Route{
//		Method: http.MethodGet, Path: "/settings", PageTitle: "Ticket settings",
//		Handler: http.HandlerFunc(serveSettings),
//	})
//
// Expose a webhook whose handler verifies the provider's signature.
//
//	p.HTTP(web.Route{
//		Method: http.MethodPost, Path: "/webhook", Auth: web.AuthCallbackSignature,
//		Handler: http.HandlerFunc(verifyAndAcceptWebhook),
//	})
//
// Serve a public asset with a standard HTTP handler.
//
//	p.HTTP(web.Route{
//		Method: http.MethodGet, Path: "/assets/", Auth: web.AuthStatic,
//		Handler: http.StripPrefix("/assets/", http.FileServerFS(assets)),
//	})
//
// Route errors are reported during collection. Registration after startup panics.
//
// See [URLs and authentication].
//
// [URLs and authentication]: https://alonabot.github.io/en/docs/advanced/http#urls-and-authentication
func (p *Plugin) HTTP(route web.Route) { registerHTTP(p, route) }

// HTTP registers a route on the parent plugin's component prefix.
//
//	sub.HTTP(web.Route{Method: http.MethodGet, Path: "/health", Handler: health})
//
// Route errors are reported during collection. Registration after startup panics.
//
// See [Plugin.HTTP] for more examples.
func (s *SubPlugin) HTTP(route web.Route) { registerHTTP(s, route) }

// adapterHTTPRegistration registers routes only for the current Adapter startup.
type adapterHTTPRegistration struct{ *registry.HTTPState }

// HTTP registers a route during the current Adapter startup callback.
//
//	routes.HTTP(web.Route{Method: http.MethodGet, Path: "/health", Handler: health})
//
// Route errors are reported at startup. Registration after RegisterHTTP returns panics.
func (r *adapterHTTPRegistration) HTTP(route web.Route) { registerHTTP(r, route) }

// registerHTTP translates the public route before the shared registration checks.
func registerHTTP(owner registry.HTTPOwner, route web.Route) {
	registry.RegisterHTTP(owner, registry.HTTPRoute{
		Method: route.Method, Path: route.Path, Handler: route.Handler,
		Auth: pb.HttpAuthMode(route.Auth), PageTitle: route.PageTitle, PagePurpose: string(route.PagePurpose),
	})
}
