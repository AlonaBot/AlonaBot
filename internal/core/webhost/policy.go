package webhost

import (
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
)

const (
	// SandboxCSP 隔离组件响应和 Core 提供的页面文件。
	SandboxCSP         = "sandbox allow-scripts allow-forms allow-popups"
	untypedContentType = "application/octet-stream"
)

// pluginWriter 为插件页面绑定响应头约束，并覆盖反向代理的应答改写路径。
func (h *Host) pluginWriter(w http.ResponseWriter, r *http.Request) *responseWriter {
	rest := strings.TrimPrefix(r.URL.Path, pluginPrefix)
	pluginID, _, _ := strings.Cut(rest, "/")
	apply := func(header http.Header) { h.pluginHeaders(header, pluginID) }
	return &responseWriter{ResponseWriter: w, before: apply, after: func(header http.Header) {
		h.stripPluginHeaders(header, pluginID)
	}, modify: func(response *http.Response) error {
		apply(response.Header)
		if h.opt.PublicOnly {
			h.rewriteLocation(response, pluginID)
		}
		return nil
	}}
}

// rewriteLocation 将组件的绝对路径重定向指向宿主挂载位置。
func (h *Host) rewriteLocation(response *http.Response, pluginID string) {
	raw := response.Header.Get("Location")
	location, err := url.Parse(raw)
	if raw == "" || err != nil || location.Opaque != "" {
		return
	}
	mount := strings.TrimRight(h.opt.BaseURL.Path, "/")
	if location.Host != "" {
		switch {
		case strings.EqualFold(location.Host, response.Request.URL.Host):
			location.Scheme, location.Host = h.opt.BaseURL.Scheme, h.opt.BaseURL.Host
		case !strings.EqualFold(location.Host, h.opt.BaseURL.Host) || !publicRoute(location.Path):
			return
		}
	} else if !strings.HasPrefix(location.Path, "/") {
		resolved := response.Request.URL.ResolveReference(location)
		location.Path, location.RawPath, location.RawQuery = resolved.Path, resolved.RawPath, resolved.RawQuery
	}
	if mount != "" {
		if relative, ok := strings.CutPrefix(location.Path, mount); ok && publicRoute(relative) {
			response.Header.Set("Location", location.String())
			return
		}
	}
	prefix := mount
	if !publicRoute(location.Path) {
		prefix += pluginPrefix + pluginID
	}
	if location.RawPath != "" {
		location.RawPath = (&url.URL{Path: prefix}).EscapedPath() + location.RawPath
	}
	location.Path = prefix + location.Path
	response.Header.Set("Location", location.String())
}

// publicRoute 报告路径是否位于公开的插件或媒体命名空间。
func publicRoute(path string) bool {
	return strings.HasPrefix(path, pluginPrefix) || strings.HasPrefix(path, "/media/")
}

// pluginHeaders 清理插件响应头，再设置沙箱策略、类型嗅探保护和默认类型。
func (h *Host) pluginHeaders(header http.Header, pluginID string) {
	h.stripPluginHeaders(header, pluginID)
	header.Set("Content-Security-Policy", SandboxCSP)
	header.Set("X-Content-Type-Options", "nosniff")
	if header.Get("Content-Type") == "" {
		// 阻止公开 Listener 将缺失 MIME 的正文重新嗅探成 HTML。
		header.Set("Content-Type", untypedContentType)
	}
}

// stripPluginHeaders 删除受 Core 管理的响应头及插件不应设置的 Cookie。
func (h *Host) stripPluginHeaders(header http.Header, pluginID string) {
	// 遍历原始键，同时清除插件直接写入 map 的非规范大小写。
	for key, values := range header {
		name := strings.TrimPrefix(strings.ToLower(key), strings.ToLower(http.TrailerPrefix))
		switch name {
		case "content-security-policy", "x-content-type-options":
			delete(header, key)
		case "access-control-allow-credentials":
			delete(header, key)
			slog.Warn(fmt.Sprintf("Removed a credential CORS header from the response of component %s", pluginID), "plugin_id", pluginID)
		case "set-cookie":
			delete(header, key)
			for _, value := range values {
				name, _, _ := strings.Cut(value, "=")
				slog.Warn(fmt.Sprintf("Removed cookie %s from the response of component %s", strings.TrimSpace(name), pluginID), "plugin_id", pluginID, "cookie_name", strings.TrimSpace(name))
			}
		}
	}
}

// responseWriter 在写头前执行策略，Unwrap 保留 ResponseController 的流式能力。
// ModifyResponse 由代理在上游响应写出前调用，也覆盖协议升级直接写头的路径。
type responseWriter struct {
	http.ResponseWriter
	before func(http.Header)
	after  func(http.Header)
	modify func(*http.Response) error
	wrote  bool
}

// WriteHeader 写出受约束的响应头，已提交最终状态时忽略重复写入。
func (w *responseWriter) WriteHeader(status int) {
	if w.wrote {
		return
	}
	w.before(w.Header())
	if status >= http.StatusOK || status == http.StatusSwitchingProtocols {
		w.wrote = true
	}
	w.ResponseWriter.WriteHeader(status)
}

// Write 在首次写入正文前提交默认状态及受约束的响应头。
func (w *responseWriter) Write(value []byte) (int, error) {
	if !w.wrote {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(value)
}

// FlushError 提交尚未发送的响应头并将刷新转发给底层 writer。
func (w *responseWriter) FlushError() error {
	if !w.wrote {
		w.WriteHeader(http.StatusOK)
	}
	return http.NewResponseController(w.ResponseWriter).Flush()
}

// Unwrap 返回底层 writer，供 HTTP 响应控制器查找扩展能力。
func (w *responseWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// ModifyResponse 将当前插件的响应头约束应用到反向代理应答。
func (w *responseWriter) ModifyResponse(response *http.Response) error {
	return w.modify(response)
}
