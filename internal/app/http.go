package app

import (
	"context"
	"net/http"
	"sync"
	"time"
)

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

// Handler 返回本次 Core 的公开路由入口。
func (c *Core) Handler() http.Handler { return c.handler }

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
