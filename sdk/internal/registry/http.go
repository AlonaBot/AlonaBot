package registry

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"path"
	"slices"
	"strings"
	"sync"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk/internal/expr"
	"github.com/AlonaBot/AlonaBot/sdk/permission/request"
)

// PageInstanceConfig identifies an adapter's account configuration page.
const PageInstanceConfig = "instance_config"

// PluginRegistrationClosed is the common panic message for registration after plugin startup.
const PluginRegistrationClosed = "plugin registration is closed after Run starts"

// HTTPRoute describes a handler at a path relative to the component URL prefix, with optional page metadata.
type HTTPRoute struct {
	Method      string
	Path        string
	Handler     http.Handler
	Permission  expr.HTTP
	PageTitle   string
	PagePurpose string
}

// HTTPOwner identifies the plugin, subplugin or adapter startup state that owns route registration.
type HTTPOwner interface {
	httpRegistration() *HTTPState
}

// HTTPState stores route declarations for one component. The zero value supports plugins.
type HTTPState struct {
	mu      sync.Mutex // Serializes registration, collection and freeze.
	pending []*HTTPRegistration
	adapter bool
	frozen  bool
}

// httpRegistration returns the component's shared route registration state.
func (s *HTTPState) httpRegistration() *HTTPState { return s }

// NewAdapterHTTPState creates a route registry for one adapter startup.
func NewAdapterHTTPState() *HTTPState { return &HTTPState{adapter: true} }

// FreezeHTTP closes route registration for owner. Later registration panics.
func FreezeHTTP(owner HTTPOwner) {
	s := owner.httpRegistration()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.frozen = true
}

// HTTPRegistration tracks a reserved route and the calls that end its declaration.
type HTTPRegistration struct {
	state       *HTTPState
	route       HTTPRoute
	handles     int
	afterHandle bool
}

// RegisterHTTP reserves a route's position before its options and handler are set.
func RegisterHTTP(owner HTTPOwner, method, path string) *HTTPRegistration {
	s := owner.httpRegistration()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.checkOpen()

	pending := &HTTPRegistration{state: s, route: HTTPRoute{Method: method, Path: path, Permission: expr.RequestTree(request.OwnPage)}}
	s.pending = append(s.pending, pending)
	return pending
}

// Configure applies an option and records changes made after Handle.
func (p *HTTPRegistration) Configure(configure func(*HTTPRoute)) {
	p.state.mu.Lock()
	defer p.state.mu.Unlock()
	p.state.checkOpen()
	if p.handles != 0 {
		p.afterHandle = true
	}

	configure(&p.route)
}

// Handle binds the handler and records the number of assignments.
func (p *HTTPRegistration) Handle(handler http.Handler) {
	p.state.mu.Lock()
	defer p.state.mu.Unlock()
	p.state.checkOpen()
	p.handles++
	p.route.Handler = handler
}

// checkOpen panics after the component closes HTTP registration. The caller holds mu.
func (s *HTTPState) checkOpen() {
	if s.frozen {
		if s.adapter {
			panic("adapter HTTP registration is closed after RegisterHTTP returns")
		}
		panic(PluginRegistrationClosed)
	}
}

// CollectHTTP validates declarations in registration order and returns valid routes and all registration errors.
func CollectHTTP(owner HTTPOwner) ([]HTTPRoute, error) {
	s := owner.httpRegistration()
	s.mu.Lock()
	defer s.mu.Unlock()

	var routes []HTTPRoute
	var errs []error
	for _, pending := range s.pending {
		// 1. Validate builder completion before collecting routes.
		route := pending.route
		if pending.handles != 1 || pending.afterHandle {
			errs = append(errs, fmt.Errorf("http route %s %q requires exactly one Handle as the last registration step", route.Method, route.Path))
			continue
		}

		// 2. A route reserves its method, path and page purpose only after validation.
		if err := s.checkRoute(route, routes); err != nil {
			errs = append(errs, fmt.Errorf("http route %s %q: %w", route.Method, route.Path, err))
			continue
		}
		routes = append(routes, route)
	}
	return routes, errors.Join(errs...)
}

// checkRoute validates a route's handler, authentication, page role and uniqueness. The caller holds mu.
func (s *HTTPState) checkRoute(route HTTPRoute, routes []HTTPRoute) error {
	// 1. Check the handler and public path using the caller's original method and path.
	handlerFunc, isFunc := route.Handler.(http.HandlerFunc)
	switch {
	case route.Handler == nil || (isFunc && handlerFunc == nil):
		return errors.New("handler is nil")
	case !validHTTPMethod(route.Method):
		return errors.New("method must be standard and uppercase")
	case !canonicalHTTPPath(route.Path):
		return errors.New("path must start with / and be canonical")
	}

	// 2. Check authentication and page purpose against the component's role.
	if err := validate.RoutePermission(&pb.RouteDescriptor{Kind: pb.RouteKind_ROUTE_KIND_HTTP, Permission: route.Permission.Descriptor()}); err != nil {
		return err
	}
	switch route.PagePurpose {
	case "":
	case PageInstanceConfig:
		if !s.adapter {
			return errors.New("instance_config pages require an adapter component")
		}
		if strings.TrimSpace(route.PageTitle) == "" || route.Method != http.MethodGet || !validate.ManagementOnly(route.Permission.Descriptor()) {
			return errors.New("instance_config page requires a title, GET, and Core session authentication")
		}
		if slices.ContainsFunc(routes, func(existing HTTPRoute) bool { return existing.PagePurpose == PageInstanceConfig }) {
			return errors.New("an adapter can declare only one instance_config page")
		}
	default:
		return fmt.Errorf("unknown page purpose %q", route.PagePurpose)
	}

	// 3. Reject duplicate methods and paths within the component, including its subplugins.
	for _, existing := range routes {
		if existing.Method == route.Method && existing.Path == route.Path {
			return errors.New("method and path registered twice")
		}
	}
	return nil
}

// validHTTPMethod reports whether method is one of the uppercase methods accepted by the protocol.
func validHTTPMethod(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodConnect, http.MethodOptions, http.MethodTrace, http.MethodPatch:
		return true
	}
	return false
}

// canonicalHTTPPath checks the original path and allows a trailing slash for prefix matching.
func canonicalHTTPPath(raw string) bool {
	canonical := path.Clean(raw)
	if strings.HasSuffix(raw, "/") && canonical != "/" {
		canonical += "/"
	}
	return strings.HasPrefix(raw, "/") && canonical == raw && !strings.ContainsAny(raw, "?#") && !strings.Contains(raw, "..")
}

// MatchHTTP selects the longest exact or slash-terminated route for method.
// The second result reports a path match even when the method is absent.
func MatchHTTP(routes []HTTPRoute, method, path string) (*HTTPRoute, bool) {
	var selected *HTTPRoute
	pathExists := false
	for i := range routes {
		candidate := &routes[i]
		if path != candidate.Path && (!strings.HasSuffix(candidate.Path, "/") || !strings.HasPrefix(path, candidate.Path)) {
			continue
		}
		pathExists = true
		if method == candidate.Method && (selected == nil || len(candidate.Path) > len(selected.Path)) {
			selected = candidate
		}
	}
	return selected, pathExists
}

// Admit runs pending checks before exposing a grant to the handler.
func (route HTTPRoute) Admit(w http.ResponseWriter, r *http.Request, webUI, own bool) bool {
	decision, grant, err := route.Permission.Authorize(r, webUI, own)
	if err != nil {
		slog.Error("HTTP permission check failed", "error", err)
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return false
	}
	if !decision.Allowed {
		http.Error(w, http.StatusText(decision.Status), decision.Status)
		return false
	}
	if !grant {
		r.Header.Del(wire.HeaderAdminGrant)
	}
	return true
}
