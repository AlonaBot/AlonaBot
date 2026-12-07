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

// httpListener 持有一次 Run 的 HTTP 资源；准备期创建端点，激活后复用 activation 的 ready gate。
// routes/token 在 Serve 启动前写入；activation 通过原子指针发布，关闭按首次停止的截止执行一次。
type httpListener struct {
	runtime    *componentSession
	routes     []registry.HTTPRoute
	listener   net.Listener
	server     *http.Server
	token      []byte // token 的十六进制，仅在进入用户 Handler 前比较
	activation atomic.Pointer[activation]
	mu         sync.Mutex // 保护 hijacked 与 closing；关闭连接时释放锁
	hijacked   map[*httpConnection]struct{}
	closing    bool
	closeOnce  sync.Once
}

// newHTTPListener 为已登记路由保留本次 Session 的 Listener 状态；零路由返回 nil。
func newHTTPListener(routes []registry.HTTPRoute, runtime *componentSession) *httpListener {
	if len(routes) == 0 {
		return nil
	}
	return &httpListener{routes: routes, runtime: runtime}
}

// start 校验 Bootstrap 代理凭证并在 loopback 启动 HTTP 服务。
func (h *httpListener) start(boot *pb.Bootstrap) error {
	// 1. 确认 Core 下发的凭证有效，再开启对外端点。
	token := boot.GetHttpProxyAuth().GetToken()
	if len(token) != validate.HTTPProxyTokenBytes {
		return errors.New("bootstrap is missing a valid HTTP proxy credential")
	}

	// 2. 发布连接跟踪状态和凭证，让 Serve 可以处理首个请求。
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

// report 把已启动的 Listener 地址写入 REGISTER 的 HttpListener。
func (h *httpListener) report(r *pb.Register) {
	address := h.listener.Addr().(*net.TCPAddr)
	r.HttpListener = &pb.HttpListener{Host: address.IP.String(), Port: uint32(address.Port)}
}

// close 回收已劫持连接并在截止前排空请求；尚未启动的 Listener 无需关闭。
func (h *httpListener) close(deadline time.Time) {
	if h.server == nil {
		return
	}
	h.closeOnce.Do(func() {
		// 1. Shutdown 不回收 Hijack 交给用户的连接；先冻结登记，再在锁外关闭快照。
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

		// 2. 给普通请求留出停止预算，超出预算后强制关闭连接。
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

// serveHTTP 校验代理身份与 Session 准入，再按原始路径派发请求并保留取消传播。
func (h *httpListener) serveHTTP(w http.ResponseWriter, r *http.Request) {
	// 1. 所有请求先验 Session 凭证；未激活端点同样拒绝伪造身份。
	if subtle.ConstantTimeCompare([]byte(r.Header.Get(wire.HeaderProxyAuth)), h.token) != 1 {
		http.Error(w, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)
		return
	}
	a := h.activation.Load()
	if a == nil {
		http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
		return
	}
	// 与 ACTIVATED 写出同步，复用 RPC 门禁，避免首个代理请求读到过期的 ready 状态。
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

	// 2. 与 Core 一致：对未清理 Path 按 method 选择最长精确/尾斜杠前缀。
	var selected *registry.HTTPRoute
	pathExists := false
	for i := range h.routes {
		candidate := &h.routes[i]
		if r.URL.Path != candidate.Path && !(strings.HasSuffix(candidate.Path, "/") && strings.HasPrefix(r.URL.Path, candidate.Path)) {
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

	// 3. 取得回调准入后移除内部代理凭证，沿用请求 context 的取消信号。
	if !h.runtime.beginCallback() {
		http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
		return
	}
	defer h.runtime.callbacks.Done()
	r.Header.Del(wire.HeaderProxyAuth)
	selected.Handler.ServeHTTP(w, r.WithContext(a.l.runtime.context(r.Context())))
}

// appendHTTPRoutes 把冻结的路由追加到 REGISTER 的 Routes，并以认证方式派生公开标记。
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

// httpOffer 返回本次 HELLO 的能力；有 Listener 时同时支持并要求 HTTP 能力。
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

// httpNetworkListener 包装 SDK 接受的连接，使用户关闭 Hijack 连接时也能释放登记。
type httpNetworkListener struct {
	net.Listener
	owner *httpListener
}

// Accept 为成功接入的连接附加 Listener 的劫持连接跟踪，保留原始错误。
func (l *httpNetworkListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return &httpConnection{Conn: conn, owner: l.owner}, nil
}

// httpConnection 关闭时从所属 Listener 的劫持连接表移除自身。
type httpConnection struct {
	net.Conn
	owner *httpListener
}

// Close 释放劫持连接登记并返回底层连接的关闭结果。
func (c *httpConnection) Close() error {
	c.owner.mu.Lock()
	delete(c.owner.hijacked, c)
	c.owner.mu.Unlock()
	return c.Conn.Close()
}

// connectionState 追踪交给 Handler 的连接，并回收停止期间才完成劫持的连接。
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
		_ = tracked.Close() // 停止快照之后才完成的 Hijack 同样回收。
	}
}

// activate 发布本次 Session 的回调准入门禁。
func (h *httpListener) activate(a *activation) { h.activation.Store(a) }

// HTTP registers a route on the plugin's component prefix.
//
//	p.HTTP(web.Route{Method: http.MethodGet, Path: "/health", Handler: health})
//
// Route errors are reported during collection. Registration after startup panics.
func (p *Plugin) HTTP(route web.Route) { registerHTTP(p, route) }

// HTTP registers a route on the parent plugin's component prefix.
//
//	sub.HTTP(web.Route{Method: http.MethodGet, Path: "/health", Handler: health})
//
// Route errors are reported during collection. Registration after startup panics.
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
