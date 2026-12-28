package session

import (
	"context"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
)

const httpCapabilityVersion = validate.HTTPListenerVersion

// HTTPListener serves registered routes for one Session. It starts during preparation
// and accepts authenticated requests once activation opens admission.
type HTTPListener struct {
	runtime    *Runtime
	routes     []registry.HTTPRoute
	listener   net.Listener
	server     *http.Server
	token      []byte // hex-encoded proxy credential set before Serve starts
	activation atomic.Pointer[Activation]
	mu         sync.Mutex // guards hijacked and closing; release before closing connections
	hijacked   map[*httpConnection]struct{}
	closing    bool
	closeOnce  sync.Once
}

// NewHTTPListener retains routing state for this Session, or returns nil when there are no routes.
func NewHTTPListener(routes []registry.HTTPRoute, runtime *Runtime) *HTTPListener {
	if len(routes) == 0 {
		return nil
	}
	return &HTTPListener{routes: routes, runtime: runtime}
}

// Routes returns the frozen HTTP routes owned by this listener.
func (h *HTTPListener) Routes() []registry.HTTPRoute { return h.routes }

// Start validates the Bootstrap proxy credential and starts the HTTP server on loopback.
func (h *HTTPListener) Start(boot *pb.Bootstrap) error {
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
	h.server = &http.Server{Handler: http.HandlerFunc(h.serveHTTP), ErrorLog: slog.NewLogLogger(registry.ComponentLogger(h.runtime.ctx).Handler(), slog.LevelError), ConnState: h.connectionState}
	go func() {
		if err := h.server.Serve(&httpNetworkListener{Listener: listener, owner: h}); err != nil && !errors.Is(err, http.ErrServerClosed) {
			registry.ComponentLogger(h.runtime.ctx).Error(fmt.Sprintf("The plugin HTTP listener failed: %v", err), "err", err)
		}
	}()
	return nil
}

// Report writes the active listener address to r.HttpListener and leaves the other fields unchanged.
func (h *HTTPListener) Report(r *pb.Register) {
	address := h.listener.Addr().(*net.TCPAddr)
	r.HttpListener = &pb.HttpListener{Host: address.IP.String(), Port: uint32(address.Port)}
}

// Close drains the HTTP server up to deadline. A listener that never started needs no cleanup.
func (h *HTTPListener) Close(deadline time.Time) {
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
			registry.ComponentLogger(h.runtime.ctx).Error(fmt.Sprintf("Failed to stop the plugin HTTP listener: %v", err), "err", err)
			if closeErr := h.server.Close(); closeErr != nil {
				registry.ComponentLogger(h.runtime.ctx).Error(fmt.Sprintf("Failed to close the plugin HTTP connections: %v", closeErr), "err", closeErr)
			}
		}
	})
}

// serveHTTP authenticates the proxy, checks Session admission and dispatches the uncleaned request path.
func (h *HTTPListener) serveHTTP(w http.ResponseWriter, r *http.Request) {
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
	selected, pathExists := registry.MatchHTTP(h.routes, r.Method, r.URL.Path)
	if selected == nil {
		if pathExists {
			http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
		} else {
			http.NotFound(w, r)
		}
		return
	}

	// 3. Track the callback and strip the internal credential before passing the request to user code.
	if !h.runtime.BeginCallback() {
		http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
		return
	}
	defer h.runtime.EndCallback()
	r.Header.Del(wire.HeaderProxyAuth)
	r = r.WithContext(a.l.Runtime.Context(r.Context()))
	if mode := r.Header.Get(wire.HeaderRequestCheck); mode != "" {
		r.RemoteAddr = r.Header.Get(wire.HeaderRequestRemote)
		r.Header.Del(wire.HeaderRequestCheck)
		r.Header.Del(wire.HeaderRequestRemote)
		if !selected.Admit(w, r, mode == wire.RequestWebUI || mode == wire.RequestOwnPage, mode == wire.RequestOwnPage) {
			return
		}
	}
	selected.Handler.ServeHTTP(w, r)
}

// AppendHTTPRoutes appends the registered routes to r.Routes, preserving each request condition.
func AppendHTTPRoutes(r *pb.Register, routes []registry.HTTPRoute) {
	for _, route := range routes {
		r.Routes = append(r.Routes, &pb.RouteDescriptor{
			RouteId:        "http." + route.Method + "." + hex.EncodeToString([]byte(route.Path)),
			Kind:           pb.RouteKind_ROUTE_KIND_HTTP,
			DefaultEnabled: true,
			Spec:           &pb.RouteDescriptor_Http{Http: &pb.HttpRouteSpec{Method: route.Method, Path: route.Path}},
			Permission:     route.Permission.Descriptor(),
		})
	}
}

// httpOffer returns the HELLO capabilities and requires HTTP support when routes need a listener.
func httpOffer(l Launch) (supported, required []*pb.ProtocolCapability) {
	supported = append([]*pb.ProtocolCapability(nil), sdkOffer.Supported...)
	required = append([]*pb.ProtocolCapability(nil), sdkOffer.Required...)
	if l.HTTP != nil {
		capability := &pb.ProtocolCapability{Name: wire.CapabilityHTTPListener, Version: httpCapabilityVersion}
		supported = append(supported, capability)
		required = append(required, capability)
	}
	return supported, required
}

// httpNetworkListener wraps accepted connections so closing a hijacked connection releases its entry.
type httpNetworkListener struct {
	net.Listener
	owner *HTTPListener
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
	owner *HTTPListener
}

// Close removes the hijack entry and returns the underlying connection's close error.
func (c *httpConnection) Close() error {
	c.owner.mu.Lock()
	delete(c.owner.hijacked, c)
	c.owner.mu.Unlock()
	return c.Conn.Close()
}

// connectionState tracks hijacked connections and closes those handed off after shutdown starts.
func (h *HTTPListener) connectionState(conn net.Conn, state http.ConnState) {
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

// Activate publishes the Session's admission state for HTTP requests.
func (h *HTTPListener) Activate(a *Activation) { h.activation.Store(a) }

// StartHTTP starts the listener during preparation when there are registered routes.
func (l Launch) StartHTTP(boot *pb.Bootstrap) error {
	if l.HTTP == nil {
		return nil
	}
	return l.HTTP.Start(boot)
}

// ReportHTTP records the bound HTTP endpoint if this launch has a listener.
func (l Launch) ReportHTTP(reg *pb.Register) {
	if l.HTTP != nil {
		l.HTTP.Report(reg)
	}
}

// CloseHTTP closes the launch's listener within the given deadline.
func (l Launch) CloseHTTP(deadline time.Time) {
	if l.HTTP != nil {
		l.HTTP.Close(deadline)
	}
}
