package wire

import (
	"io"
	"net/http"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/validate"
)

// HeaderProxyAuth 指定 Core 注入、SDK 校验的内部凭证头，值为本 Session 代理 token 的十六进制。
const HeaderProxyAuth = "X-Alonabot-Proxy-Auth"

// CapabilityHTTPListener 指定 HTTP Listener 协议能力名，版本为 1。
const CapabilityHTTPListener = validate.CapabilityHTTPListener

// HeaderAdminGrant 指定 Core 签发的请求期管理页凭证头。
const HeaderAdminGrant = "X-Alonabot-Admin-Grant"

const (
	// HeaderPageComponent 由管理页面桥写入来源组件。
	HeaderPageComponent = "X-Alonabot-Page-Component"
	// HeaderRequestCheck 仅在 Core 需要 SDK 继续检查时携带可信身份。
	HeaderRequestCheck = "X-Alonabot-Request-Check"
	// RequestExternal 表示未通过管理认证的请求。
	RequestExternal = "external"
	// RequestWebUI 表示已通过管理认证的请求。
	RequestWebUI = "webui"
	// RequestOwnPage 表示已通过管理认证的本组件页面请求。
	RequestOwnPage = "own"
	// HeaderRequestRemote 传递代理前的请求地址。
	HeaderRequestRemote = "X-Alonabot-Request-Remote"
	// HeaderAuthFailure 标记 Core 管理认证失败。
	HeaderAuthFailure = "X-Alonabot-Auth-Failure"
)

// StripHTTPIdentity 清理转发副本的身份字段，正文读完后仅同步允许的 trailer。
func StripHTTPIdentity(in, out *http.Request) {
	stripIdentity(out.Header)
	stripIdentity(out.Trailer)
	if out.Body != nil && len(out.Trailer) != 0 {
		out.Body = &requestTrailerBody{ReadCloser: out.Body, incoming: in.Trailer, outgoing: out.Trailer}
	}
}

// stripIdentity 清除外部身份、代理凭证与转发标记。
func stripIdentity(header http.Header) {
	for name := range header {
		key := strings.ToLower(name)
		if strings.HasPrefix(key, "x-alonabot-") || strings.HasPrefix(key, "x-forwarded-") ||
			key == "authorization" || key == "proxy-authorization" || key == "cookie" || key == "forwarded" {
			delete(header, name)
		}
	}
}

// requestTrailerBody 在正文完成时把入站 trailer 值同步到 ReverseProxy 预先克隆的出站映射。
type requestTrailerBody struct {
	io.ReadCloser
	incoming http.Header
	outgoing http.Header // 只包含已声明且通过凭证过滤的出站字段。
}

// Read 在底层返回 EOF 后填入已声明的出站 trailer 值，并原样返回读取结果。
func (b *requestTrailerBody) Read(buffer []byte) (int, error) {
	n, err := b.ReadCloser.Read(buffer)
	if err == io.EOF {
		for name := range b.outgoing {
			b.outgoing[name] = b.incoming[name]
		}
	}
	return n, err
}
