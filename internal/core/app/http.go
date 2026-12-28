package app

import (
	"context"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/api"
	"github.com/AlonaBot/AlonaBot/internal/core/auth"
	componentops "github.com/AlonaBot/AlonaBot/internal/core/component"
	"github.com/AlonaBot/AlonaBot/internal/core/config/apply"
	"github.com/AlonaBot/AlonaBot/internal/core/gc"
	"github.com/AlonaBot/AlonaBot/internal/core/httpproxy"
	"github.com/AlonaBot/AlonaBot/internal/core/profile/edit"
	"github.com/AlonaBot/AlonaBot/internal/core/secret"
	"github.com/AlonaBot/AlonaBot/internal/core/webhost"
	"github.com/AlonaBot/AlonaBot/internal/shared/httpapi"
)

// openHTTP 先绑定组件代理，再按监听选项决定是否创建后台站点。嵌入宿主始终只获得公开入口。
func (s *startup) openHTTP(installer *componentops.Installer, editor *apply.Editor, profiles *edit.Editor) error {
	c := s.core
	authentication := auth.New(c.store.Admin, time.Now, s.baseURL, s.dir)
	proxy := httpproxy.New(authentication)
	proxy.AdminGrants, proxy.RequestTimeout = profiles.AdminGrants, c.values.RequestTimeout
	proxy.SetWake(c.assembly.router.RouteSnapshot, c.assembly.slots.EnsureActive)
	c.assembly.slots.Bindings.SetHTTP(proxy)
	if c.embedded {
		c.handler = newEmbeddedHTTP(webhost.New(webhost.Options{BaseURL: s.baseURL, Proxy: proxy, Media: c.assembly.media, PublicOnly: true}), c.values.StopTotal)
		if s.options.Listen == nil {
			slog.Info("Core started")
			return nil
		}
	}
	routes := s.httpRoutes(installer, editor, profiles)
	root := c.rootHandler(routes, authentication, s.writesReady)
	site := webhost.New(webhost.Options{BaseURL: s.baseURL, Proxy: proxy, Root: root, Media: c.assembly.media})
	if err := c.serveHTTP(s.configuration.Listen, s.baseURL.Host, site); err != nil {
		return err
	}
	containerWithoutProxies := s.containerHTTP && len(s.configuration.TrustedProxies) == 0
	if s.nonLoopback && containerWithoutProxies {
		slog.Warn("listening on all interfaces inside a container; publish the port to the host loopback only")
	}
	slog.Info("HTTP listener started at "+s.core.http.Addr, "listen", s.core.http.Addr)
	slog.Info("Core started")
	return nil
}

// rootHandler 将登录、受保护的 API、扩展页面和 WebUI 挂到同一个受控主机。
func (c *Core) rootHandler(routes *api.Routes, authentication *auth.Auth, writesReady <-chan struct{}) http.Handler {
	rootMux := http.NewServeMux()
	authentication.Routes(rootMux)
	administration := c.adminHandler(routes.Handler(authentication), writesReady)
	rootMux.Handle(httpapi.Prefix+"/", administration)
	rootMux.Handle("/api/", administration)
	rootMux.Handle("/plugin-pages/", administration)
	rootMux.Handle("/api", administration)
	static := routes.Packages.WebUI()
	rootMux.Handle("/", static)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/"), "/")
		// 让所属入口拒绝原始路径，避免 ServeMux 先清理再重定向到另一份资源。
		if r.URL.Path != "/" && (!fs.ValidPath(name) || strings.ContainsAny(name, "\\:\x00")) {
			if strings.HasPrefix(r.URL.Path, "/api/") {
				administration.ServeHTTP(w, r)
			} else {
				static.ServeHTTP(w, r)
			}
			return
		}
		rootMux.ServeHTTP(w, r)
	})
}

// adminHandler 只串行化元数据写入及后置回收。调试、重启和自更新由各自的门禁控制。
func (c *Core) adminHandler(next http.Handler, writesReady <-chan struct{}) http.Handler {
	var metadataWrites sync.Mutex // 覆盖元数据写入与随后的引用回收。
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-c.stopping:
			http.Error(w, "Core is stopping", http.StatusServiceUnavailable)
			return
		default:
		}

		if r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions {
			next.ServeHTTP(w, r)
			return
		}
		select {
		case <-writesReady:
		case <-c.stopping:
			http.Error(w, "Core is stopping", http.StatusServiceUnavailable)
			return
		}
		// 调试调用沿业务链等待平台或 Handler，使用各自生命周期锁；进程生命周期与自更新写端点使用独立非阻塞互斥锁，
		// 不受元数据写锁阻塞且不触发后置资源回收。
		debugCall := r.Method == http.MethodPost && (r.URL.Path == httpapi.Prefix+"/debug/events" || r.URL.Path == httpapi.Prefix+"/debug/adapters/call")
		coreLifecycle := strings.HasPrefix(r.URL.Path, httpapi.Prefix+"/core/lifecycle/")
		coreUpdate := strings.HasPrefix(r.URL.Path, httpapi.Prefix+"/core/update/")
		if debugCall || coreLifecycle || coreUpdate {
			next.ServeHTTP(w, r)
			return
		}
		metadataWrites.Lock()
		defer metadataWrites.Unlock()
		next.ServeHTTP(w, r)
		// 元数据操作也需要回收；统一排入运行循环，避免和候选准备交错。
		if err := c.assembly.slots.Queue.Do(context.WithoutCancel(r.Context()), func(ctx context.Context) error {
			_, err := gc.Collect(ctx, c.store, secret.New(c.store.Component), filepath.Join(c.dir, "packages"))
			return err
		}); err != nil {
			slog.Error(fmt.Sprintf("Failed to collect resources after a management operation: %v", err), "error", err)
		}
	})
}

// serveHTTP 成功绑定端口后才交接监听地址与异步错误通知。
func (c *Core) serveHTTP(listen, host string, site http.Handler) error {
	listener, err := net.Listen("tcp", listen)
	if err != nil {
		return fmt.Errorf("listen HTTP: %w", err)
	}
	if harness := c.assembly.harness; harness != nil {
		harness.DebugURL = "http://" + listener.Addr().String()
		harness.DebugHost = host
	}
	c.http = &http.Server{Addr: listener.Addr().String(), Handler: site, ErrorLog: slog.NewLogLogger(slog.Default().Handler(), slog.LevelError)}
	c.httpErrors = make(chan error, 1)
	go func() { c.httpErrors <- c.http.Serve(listener) }()
	return nil
}

// embeddedHTTP 在不接管宿主 HTTP Server 的情况下，冻结请求接纳并等待在途请求归还。
type embeddedHTTP struct {
	handler        http.Handler
	stopTotal      time.Duration
	upgrades       context.Context // 停止时立即取消升级连接。
	cancelUpgrades context.CancelFunc
	requests       context.Context // 停止预算到期后中断其余请求。
	cancelRequests context.CancelFunc
	admission      sync.Mutex
	stopping       bool
	active         sync.WaitGroup
}

// newEmbeddedHTTP 创建一个挂载入口，stopTotal 是停止时等待普通请求的预算。
func newEmbeddedHTTP(handler http.Handler, stopTotal time.Duration) *embeddedHTTP {
	h := &embeddedHTTP{handler: handler, stopTotal: stopTotal}
	h.upgrades, h.cancelUpgrades = context.WithCancel(context.Background())
	h.requests, h.cancelRequests = context.WithCancel(context.Background())
	return h
}

// ServeHTTP 在停止门禁内登记请求，停止后立即返回 503。
func (h *embeddedHTTP) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.admission.Lock()
	if h.stopping {
		h.admission.Unlock()
		http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
		return
	}
	h.active.Add(1)
	h.admission.Unlock()
	defer h.active.Done()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	if r.Header.Get("Upgrade") != "" {
		defer context.AfterFunc(h.upgrades, cancel)()
	} else {
		// 取消 context 不能唤醒阻塞在连接上的读写，到期时一并设置连接截止时间。
		interrupted := make(chan struct{})
		stop := context.AfterFunc(h.requests, func() {
			defer close(interrupted)
			cancel()
			connection := http.NewResponseController(w)
			_ = connection.SetReadDeadline(time.Now())
			_ = connection.SetWriteDeadline(time.Now())
		})
		defer func() {
			if !stop() {
				<-interrupted // ResponseWriter 只在本方法返回前有效。
			}
		}()
	}
	h.handler.ServeHTTP(w, r.WithContext(ctx))
}

// drain 关闭升级连接并等待此前接纳的请求，预算到期后中断仍在读写的连接。可与已经发起的停止并发调用。
func (h *embeddedHTTP) drain() {
	h.admission.Lock()
	h.stopping = true
	h.admission.Unlock()
	h.cancelUpgrades()
	defer time.AfterFunc(h.stopTotal, h.cancelRequests).Stop()
	h.active.Wait()
}
