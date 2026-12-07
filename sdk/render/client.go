package render

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"

	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/AlonaBot/htmlrender/client"
)

// clientCache serializes settings reads and client selection for one Session.
type clientCache struct {
	lifetime context.Context // Canceled when the Session closes.
	gate     chan struct{}
	current  *renderClient // Protected by gate.
}

// renderClient keeps one transport for a settings snapshot.
type renderClient struct {
	config  client.Config
	client  *client.Client
	retired atomic.Bool
}

var caches sync.Map // *wire.Session to *clientCache

// sessionClients finds the component's cache and retires it when the Session ends.
func sessionClients(session *wire.Session) *clientCache {
	if cache, ok := caches.Load(session); ok {
		return cache.(*clientCache)
	}

	lifetime, cancel := context.WithCancel(context.Background())
	current := &clientCache{lifetime: lifetime, gate: make(chan struct{}, 1)}
	if cache, loaded := caches.LoadOrStore(session, current); loaded {
		cancel()
		return cache.(*clientCache)
	}

	go func() {
		<-session.Done()
		cancel()

		current.gate <- struct{}{}
		current.replace(nil)
		caches.Delete(session)
		<-current.gate
	}()
	return current
}

// acquire refreshes settings and selects a client without serializing HTTP renders.
func (c *clientCache) acquire(ctx context.Context, session *wire.Session) (*renderClient, error) {
	// 1. Keep settings reads ordered so an older response cannot replace a newer client.
	select {
	case c.gate <- struct{}{}:
		defer func() { <-c.gate }()
	case <-ctx.Done():
		return nil, contextFailure(ctx.Err(), nil)
	}
	payload, err := registry.Call(ctx, session, wire.ServiceRenderSettings, wire.Payload{})
	if err != nil {
		if cause := ctx.Err(); cause != nil {
			return nil, contextFailure(cause, err)
		}
		if errcode.Of(err) == errcode.NotFound {
			return nil, fmt.Errorf("upgrade Core to a version that provides %s: %w", wire.ServiceRenderSettings, err)
		}
		return nil, err
	}
	endpoint, token, err := wire.ReadRenderSettings(payload)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errcode.Internal.New("decode render settings"), err)
	}

	// 2. Reuse the matching transport, or retire it when its configuration changes.
	if endpoint == "" {
		c.replace(nil)
		return nil, errcode.FailedPrecondition.New("render.endpoint is not configured in core_config.json or WebUI")
	}
	config := client.Config{Endpoint: endpoint, Token: token}
	if c.current != nil && c.current.config == config {
		return c.current, nil
	}

	// htmlrender v0.1.0 clones the standard transport to own its connection pool.
	if transport, ok := http.DefaultTransport.(*http.Transport); !ok || transport == nil {
		return nil, errcode.FailedPrecondition.New("htmlrender v0.1.0 requires http.DefaultTransport to be a non-nil *http.Transport")
	}
	renderer, err := client.New(config)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errcode.Internal.New("create render client"), err)
	}
	c.replace(&renderClient{config: config, client: renderer})
	return c.current, nil
}

// replace closes already idle connections while leaving active renders in place.
// The caller holds gate. Active renders close their connections on return.
func (c *clientCache) replace(next *renderClient) {
	if old := c.current; old != nil {
		old.retired.Store(true)
		old.release()
	}
	c.current = next
}

// release closes connections that became idle after this client's retirement.
func (c *renderClient) release() {
	if c.retired.Load() {
		_ = c.client.Close() // htmlrender closes idle connections and returns nil.
	}
}
