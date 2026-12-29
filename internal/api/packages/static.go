package packages

import (
	"compress/gzip"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	components "github.com/AlonaBot/AlonaBot/internal/core/component"
	"github.com/AlonaBot/AlonaBot/internal/core/component/catalog"
)

const iconCSP = "sandbox; default-src 'none'; style-src 'unsafe-inline'"

// WebUI 提供本次运行的开发静态根目录，或每次请求时选中的已启用 WebUI 包。
// 静态资源允许登录前读取，管理 API 与图标使用 HTTPHandler 的认证入口。
func (s *HTTPHandler) WebUI() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 1. 拒绝保留路径和非法路径，仅接受 GET 请求访问静态资源。
		name := strings.TrimPrefix(r.URL.Path, "/")
		if reservedStaticPath(r.URL.Path) || !ValidStaticPath(name) {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		// 2. 打开选定的内容，将目录和读取错误映射为 HTTP 响应；成功时从已打开的句柄提供文件。
		file, err := s.Assets.OpenWebUI(r.Context(), name)
		if err != nil {
			var detail *validate.Error
			switch {
			case errors.Is(err, components.ErrStaticDir):
				target := *r.URL
				target.Path += "/"
				if target.RawPath != "" {
					target.RawPath += "/"
				}
				http.Redirect(w, r, target.RequestURI(), http.StatusMovedPermanently)
			case errors.Is(err, components.ErrNoWebUI):
				http.Error(w, err.Error(), http.StatusServiceUnavailable)
			case errors.As(err, &detail) && detail.Code == pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION:
				http.Error(w, detail.Message, http.StatusServiceUnavailable)
			case errors.Is(err, catalog.ErrStaticNotFound):
				http.NotFound(w, r)
			default:
				staticError(w, err)
			}
			return
		}

		defer file.Close()

		// 3. 按实际文件类型协商编码，保留 ServeContent 的条件请求和范围处理。
		media, _, _ := strings.Cut(mime.TypeByExtension(path.Ext(file.Stat.Name())), ";")
		if strings.HasPrefix(media, "text/") || strings.HasSuffix(media, "+xml") || strings.HasSuffix(media, "+json") || media == "application/json" || media == "application/javascript" || media == "application/xml" {
			w.Header().Add("Vary", "Accept-Encoding")
			if r.Header.Values("Range") == nil && acceptsGzip(r.Header.Values("Accept-Encoding")) {
				writer := &gzipResponseWriter{ResponseWriter: w}
				w = writer
				defer writer.close()
			}
		}
		http.ServeContent(w, r, file.Stat.Name(), file.Stat.ModTime(), file.Content)
	})
}

const gzipCoding = "gzip"

type gzipResponseWriter struct {
	http.ResponseWriter
	stream *gzip.Writer
}

// WriteHeader 只在 ServeContent 确认发送完整文件后开启压缩。
func (w *gzipResponseWriter) WriteHeader(code int) {
	if code == http.StatusOK {
		w.Header().Del("Content-Length")
		w.Header().Set("Content-Encoding", gzipCoding)
		w.stream = gzip.NewWriter(w.ResponseWriter)
	}
	w.ResponseWriter.WriteHeader(code)
}

// Write 原样转发错误响应正文。
func (w *gzipResponseWriter) Write(p []byte) (int, error) {
	if w.stream == nil {
		return w.ResponseWriter.Write(p)
	}
	return w.stream.Write(p)
}

// close 写出 gzip 尾部。写入失败只会是客户端已断开，与 ServeContent 一样不记录。
func (w *gzipResponseWriter) close() {
	if w.stream != nil {
		_ = w.stream.Close()
	}
}

// acceptsGzip 优先采用显式 gzip 权重，其次才看通配符。
func acceptsGzip(values []string) bool {
	var wildcard bool
	for _, value := range values {
		for item := range strings.SplitSeq(value, ",") {
			coding, parameter, weighted := strings.Cut(item, ";")
			coding = strings.TrimSpace(coding)
			allowed := true
			if weighted {
				key, raw, _ := strings.Cut(parameter, "=")
				quality, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
				allowed = strings.EqualFold(strings.TrimSpace(key), "q") && err == nil && quality > 0 && quality <= 1
			}
			if strings.EqualFold(coding, gzipCoding) {
				return allowed
			}
			if coding == "*" {
				wildcard = allowed
			}
		}
	}
	return wildcard
}

// reservedStaticPath 检查路径是否属于 Core 保留的路由命名空间。
func reservedStaticPath(p string) bool {
	for _, prefix := range []string{"/plugin-pages", "/api", "/plugins", "/media", "/admin", "/healthz", "/internal", "/auth"} {
		if p == prefix || strings.HasPrefix(p, prefix+"/") {
			return true
		}
	}
	return false
}

// ValidStaticPath 校验静态文件相对路径，允许站点根和目录尾斜杠。
func ValidStaticPath(name string) bool {
	if name == "" {
		return true
	}
	return fs.ValidPath(strings.TrimSuffix(name, "/")) && !strings.ContainsAny(name, "\\:\x00")
}

// Icon 验证组件标识并返回已安装包的图标。
func (s *HTTPHandler) Icon(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := validate.PluginID(id); err != nil {
		http.NotFound(w, r)
		return
	}
	file, contentType, err := s.Assets.OpenIcon(r.Context(), id)
	if errors.Is(err, catalog.ErrStaticNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		staticError(w, err)
		return
	}
	defer file.Close()
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Security-Policy", iconCSP)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, file.Stat.Name(), file.Stat.ModTime(), file.Content)
}

// staticError 记录静态资源读取失败，向客户端返回通用内部错误。
func staticError(w http.ResponseWriter, err error) {
	slog.Error(fmt.Sprintf("Failed to read a component static file: %v", err), "error", err)
	http.Error(w, "internal server error", http.StatusInternalServerError)
}
