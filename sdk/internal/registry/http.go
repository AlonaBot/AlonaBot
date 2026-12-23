package registry

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"slices"
	"strings"
	"sync"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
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
	Auth        pb.HttpAuthMode // Registration uses Core Session authentication for the zero value.
	PageTitle   string
	PagePurpose string
	PageIcon    string // SVG source; an empty value selects the default icon.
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

	pending := &HTTPRegistration{state: s, route: HTTPRoute{Method: method, Path: path}}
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
		// 1. Validate builder completion and apply the default authentication mode.
		route := pending.route
		if pending.handles != 1 || pending.afterHandle {
			errs = append(errs, fmt.Errorf("http route %s %q requires exactly one Handle as the last registration step", route.Method, route.Path))
			continue
		}
		if route.Auth == pb.HttpAuthMode_HTTP_AUTH_MODE_UNSPECIFIED {
			route.Auth = pb.HttpAuthMode_HTTP_AUTH_MODE_CORE_SESSION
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

	// 2. Check authentication and page metadata against the component's role.
	switch route.Auth {
	case pb.HttpAuthMode_HTTP_AUTH_MODE_CORE_SESSION:
	case pb.HttpAuthMode_HTTP_AUTH_MODE_CALLBACK_STATE, pb.HttpAuthMode_HTTP_AUTH_MODE_CALLBACK_SIGNATURE, pb.HttpAuthMode_HTTP_AUTH_MODE_CALLBACK_NONCE:
		if s.adapter {
			return fmt.Errorf("invalid adapter authentication mode %d", route.Auth)
		}
	case pb.HttpAuthMode_HTTP_AUTH_MODE_PLATFORM_TOKEN:
		if !s.adapter {
			return errors.New("platform token authentication is only available to adapters")
		}
	case pb.HttpAuthMode_HTTP_AUTH_MODE_STATIC:
		if route.Method != http.MethodGet && route.Method != http.MethodHead {
			return errors.New("static routes only allow GET and HEAD")
		}
	default:
		return fmt.Errorf("invalid authentication mode %d", route.Auth)
	}
	switch route.PagePurpose {
	case "":
	case PageInstanceConfig:
		if !s.adapter {
			return errors.New("instance_config pages require an adapter component")
		}
		if strings.TrimSpace(route.PageTitle) == "" || route.Method != http.MethodGet || route.Auth != pb.HttpAuthMode_HTTP_AUTH_MODE_CORE_SESSION {
			return errors.New("instance_config page requires a title, GET, and Core session authentication")
		}
		if slices.ContainsFunc(routes, func(existing HTTPRoute) bool { return existing.PagePurpose == PageInstanceConfig }) {
			return errors.New("an adapter can declare only one instance_config page")
		}
	default:
		return fmt.Errorf("unknown page purpose %q", route.PagePurpose)
	}

	if route.PageIcon != "" {
		if err := checkSVG(route.PageIcon); err != nil {
			return fmt.Errorf("page icon: %w", err)
		}
	}

	// 3. Reject duplicate methods and paths within the component, including its subplugins.
	for _, existing := range routes {
		if existing.Method == route.Method && existing.Path == route.Path {
			return errors.New("method and path registered twice")
		}
	}
	return nil
}

// checkSVG requires well-formed XML whose root is an svg element in the SVG namespace.
// Browsers draw nothing for an image that fails either condition.
func checkSVG(source string) error {
	decoder := xml.NewDecoder(strings.NewReader(source))
	rooted := false
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			if !rooted {
				return errors.New("SVG is empty")
			}
			return nil
		}
		if err != nil {
			return err
		}
		if element, ok := token.(xml.StartElement); ok && !rooted {
			if element.Name != (xml.Name{Space: "http://www.w3.org/2000/svg", Local: "svg"}) {
				return errors.New(`root element must be <svg xmlns="http://www.w3.org/2000/svg">`)
			}
			rooted = true
		}
	}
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
