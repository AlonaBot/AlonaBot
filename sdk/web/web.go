// Package web 声明插件、子插件和 Adapter 的 HTTP 路由及页面。
//
// SDK 随组件 Session 托管 Listener，Core 在统一端口按组件包 ID 转发请求。
package web

import (
	"net/http"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
)

// Registrar 接受插件、子插件和 Adapter 启动回调收到的登记器。
type Registrar = registry.HTTPOwner

// Auth 指定 HTTP 路由的认证方式；零值使用 Core 会话认证。
type Auth int32

const (
	// AuthCoreSession 要求有效的 Core 管理会话。
	AuthCoreSession Auth = Auth(pb.HttpAuthMode_HTTP_AUTH_MODE_CORE_SESSION)
	// AuthCallbackState 由组件校验公开回调的 state。
	AuthCallbackState Auth = Auth(pb.HttpAuthMode_HTTP_AUTH_MODE_CALLBACK_STATE)
	// AuthCallbackSignature 由组件校验公开回调的签名。
	AuthCallbackSignature Auth = Auth(pb.HttpAuthMode_HTTP_AUTH_MODE_CALLBACK_SIGNATURE)
	// AuthCallbackNonce 由组件校验公开回调的 nonce。
	AuthCallbackNonce Auth = Auth(pb.HttpAuthMode_HTTP_AUTH_MODE_CALLBACK_NONCE)
	// AuthPlatformToken 由 Adapter 校验 Core 代理保留的平台凭证。
	AuthPlatformToken Auth = Auth(pb.HttpAuthMode_HTTP_AUTH_MODE_PLATFORM_TOKEN)
	// AuthStatic 声明公开的 GET 或 HEAD 静态路由。
	AuthStatic Auth = Auth(pb.HttpAuthMode_HTTP_AUTH_MODE_STATIC)
)

// PagePurpose 指定页面用途；空值表示普通页面。
type PagePurpose string

// PageInstanceConfig 标识 Adapter 唯一的账号实例配置页面。
const PageInstanceConfig PagePurpose = registry.PageInstanceConfig

// Route 声明一个方法、路径及对应的处理器和页面元数据。
type Route struct {
	Method      string // 标准大写方法，GET 与 HEAD 分别登记。
	Path        string // 组件相对路径，以 / 开头，尾斜杠允许前缀匹配。
	Handler     http.Handler
	Auth        Auth
	PageTitle   string // 非空时显示在页面目录，并为翻译提供英文缺省值。
	PagePurpose PagePurpose
}

// Register 按值登记路由，声明错误在组件启动时汇总；owner 冻结后登记会 panic。
func Register(owner Registrar, route Route) {
	registry.RegisterHTTP(owner, registry.HTTPRoute{
		Method: route.Method, Path: route.Path, Handler: route.Handler,
		Auth: pb.HttpAuthMode(route.Auth), PageTitle: route.PageTitle, PagePurpose: string(route.PagePurpose),
	})
}

// AdminGrant 读取请求携带的管理凭证，供当前 Handler 调用管理服务；头缺失时返回空串。
func AdminGrant(r *http.Request) string { return r.Header.Get(wire.HeaderAdminGrant) }
