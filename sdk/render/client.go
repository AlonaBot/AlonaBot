package render

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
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
	settings, err := fetchSettings(ctx, session)
	if err != nil {
		return nil, err
	}

	// 2. Reuse the matching transport, or retire it when its configuration changes.
	if !settings.enabled {
		c.replace(nil)
		return nil, errcode.FailedPrecondition.New("rendering is disabled in core_config.json or WebUI")
	}
	if settings.endpoint == "" {
		c.replace(nil)
		return nil, errcode.FailedPrecondition.New("render.endpoint is not configured in core_config.json or WebUI")
	}
	config := client.Config{Endpoint: settings.endpoint, Token: settings.token}
	if c.current != nil && c.current.config == config {
		return c.current, nil
	}

	// htmlrender v0.2.0 clones the standard transport to own its connection pool.
	if transport, ok := http.DefaultTransport.(*http.Transport); !ok || transport == nil {
		return nil, errcode.FailedPrecondition.New("htmlrender v0.2.0 requires http.DefaultTransport to be a non-nil *http.Transport")
	}
	renderer, err := client.New(config)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errcode.Internal.New("create render client"), err)
	}
	c.replace(&renderClient{config: config, client: renderer})
	return c.current, nil
}

// renderSettings holds the settings snapshot fetched from Core.
type renderSettings struct {
	enabled  bool
	endpoint string
	token    string
}

// fetchSettings reads the current render settings through the active component Session.
func fetchSettings(ctx context.Context, session *wire.Session) (renderSettings, error) {
	payload, err := registry.Call(ctx, session, wire.ServiceRenderSettings, wire.Payload{})
	if err != nil {
		if cause := ctx.Err(); cause != nil {
			return renderSettings{}, contextFailure(cause, err)
		}
		if errcode.Of(err) == errcode.NotFound {
			return renderSettings{}, fmt.Errorf("upgrade Core to a version that provides %s: %w", wire.ServiceRenderSettings, err)
		}
		return renderSettings{}, err
	}
	enabled, endpoint, token, err := wire.ReadRenderSettings(payload)
	if err != nil {
		return renderSettings{}, fmt.Errorf("%w: %w", errcode.Internal.New("decode render settings"), err)
	}
	return renderSettings{enabled: enabled, endpoint: endpoint, token: token}, nil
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

// healthBody is the JSON body returned by the rendering service's /healthz route.
type healthBody struct {
	Capabilities []string `json:"capabilities"`
}

// supportsRestricted reports whether the rendering service health endpoint advertises restricted rendering.
func supportsRestricted(ctx context.Context, endpoint string) (bool, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(endpoint, "/")+"/healthz", nil)
	if err != nil {
		return false, fmt.Errorf("%w: %w", errcode.InvalidArgument.New("invalid render endpoint"), err)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return false, renderFailure(ctx, err)
	}
	body, readErr := io.ReadAll(response.Body)
	if err := errors.Join(readErr, response.Body.Close()); err != nil {
		return false, renderFailure(ctx, err)
	}
	if response.StatusCode != http.StatusOK {
		return false, renderFailure(ctx, &HTTPError{StatusCode: response.StatusCode, Body: string(body)})
	}
	var health *healthBody
	if err := json.Unmarshal(body, &health); err != nil {
		return false, fmt.Errorf("%w: %w", errcode.Internal.New("decode render service health"), err)
	}
	if health == nil {
		return false, errcode.Internal.New("render service health is null")
	}
	return slices.Contains(health.Capabilities, "restricted"), nil
}
