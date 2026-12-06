package registry

import (
	"errors"
	"fmt"
	"net/http"
	"path"
	"slices"
	"strings"
	"sync"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
)

// PageInstanceConfig 标识 Adapter 的账号实例配置页面。
const PageInstanceConfig = "instance_config"

// PluginRegistrationClosed 提供插件冻结后登记时共用的 panic 消息。
const PluginRegistrationClosed = "plugin registration is closed after Run starts"

// HTTPRoute 保存相对于组件 URL 前缀的路由、页面元数据和处理器。
type HTTPRoute struct {
	Method      string
	Path        string
	Handler     http.Handler
	Auth        pb.HttpAuthMode // 登记时将零值归一为 Core 会话认证。
	PageTitle   string
	PagePurpose string
}

// HTTPOwner 封闭 HTTP 登记入口，由插件、子插件和本次启动的 Adapter 登记状态实现。
type HTTPOwner interface {
	httpRegistration() *HTTPState
}

// HTTPState 保存组件的路由和登记错误；零值用于插件。mu 同步登记、收集与冻结。
type HTTPState struct {
	mu                sync.Mutex
	routes            []HTTPRoute
	errs              []error
	adapter           bool
	frozen            bool
	hasInstanceConfig bool
}

// httpRegistration 返回组件共享的 HTTP 登记状态。
func (s *HTTPState) httpRegistration() *HTTPState { return s }

// NewAdapterHTTPState 创建一次 Adapter 启动独享的 HTTP 登记状态。
func NewAdapterHTTPState() *HTTPState { return &HTTPState{adapter: true} }

// FreezeHTTP 关闭 owner 的登记入口，此后的登记会 panic。
func FreezeHTTP(owner HTTPOwner) {
	s := owner.httpRegistration()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.frozen = true
}

// CollectHTTP 返回按登记顺序排列的路由快照及汇总的声明错误。
func CollectHTTP(owner HTTPOwner) ([]HTTPRoute, error) {
	s := owner.httpRegistration()
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.routes), errors.Join(s.errs...)
}

// RegisterHTTP 按值保存合法路由并记录声明错误；owner 冻结后登记会 panic。
func RegisterHTTP(owner HTTPOwner, route HTTPRoute) {
	// 1. 与冻结串行，确保启动后保留的登记器无法再修改快照。
	s := owner.httpRegistration()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.frozen {
		if s.adapter {
			panic("adapter HTTP registration is closed after RegisterHTTP returns")
		}
		panic(PluginRegistrationClosed)
	}

	// 2. 默认认证归一为 wire 的 Core 会话模式，再按组件角色核对声明。
	if route.Auth == pb.HttpAuthMode_HTTP_AUTH_MODE_UNSPECIFIED {
		route.Auth = pb.HttpAuthMode_HTTP_AUTH_MODE_CORE_SESSION
	}
	if err := s.checkRoute(route); err != nil {
		s.errs = append(s.errs, fmt.Errorf("http route %s %q: %w", route.Method, route.Path, err))
		return
	}

	// 3. 仅已接受的路由占用方法、路径和实例配置页名额。
	s.routes = append(s.routes, route)
	if route.PagePurpose == PageInstanceConfig {
		s.hasInstanceConfig = true
	}
}

// checkRoute 检查路由声明的完整性、角色约束和根组件内的唯一性；调用方持有 mu。
func (s *HTTPState) checkRoute(route HTTPRoute) error {
	// 1. 检查 Handler 和公开路径，保留调用方传入的方法与路径。
	handlerFunc, isFunc := route.Handler.(http.HandlerFunc)
	switch {
	case route.Handler == nil || (isFunc && handlerFunc == nil):
		return errors.New("handler is nil")
	case !validHTTPMethod(route.Method):
		return errors.New("method must be standard and uppercase")
	case !canonicalHTTPPath(route.Path):
		return errors.New("path must start with / and be canonical")
	}

	// 2. 检查角色允许的认证方式和页面用途。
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
		if s.hasInstanceConfig {
			return errors.New("an adapter can declare only one instance_config page")
		}
	default:
		return fmt.Errorf("unknown page purpose %q", route.PagePurpose)
	}

	// 3. 同一组件内的方法和路径只登记一次，子插件共享此检查。
	for _, existing := range s.routes {
		if existing.Method == route.Method && existing.Path == route.Path {
			return errors.New("method and path registered twice")
		}
	}
	return nil
}

// validHTTPMethod 判断方法是否为协议接受的标准大写 HTTP 方法。
func validHTTPMethod(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodConnect, http.MethodOptions, http.MethodTrace, http.MethodPatch:
		return true
	}
	return false
}

// canonicalHTTPPath 检查原路径是否规范，允许表示前缀匹配的尾斜杠。
func canonicalHTTPPath(raw string) bool {
	canonical := path.Clean(raw)
	if strings.HasSuffix(raw, "/") && canonical != "/" {
		canonical += "/"
	}
	return strings.HasPrefix(raw, "/") && canonical == raw && !strings.ContainsAny(raw, "?#") && !strings.Contains(raw, "..")
}
