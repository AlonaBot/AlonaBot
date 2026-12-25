package manage

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/componentresources"
	"github.com/AlonaBot/AlonaBot/internal/core/packages"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
)

const (
	webUIIndex = "index.html"
	iconCSP    = "sandbox; default-src 'none'; style-src 'unsafe-inline'"
)

var (
	errNoWebUI        = errors.New("no enabled WebUI; use alonabot plugin install to install a WebUI component")
	errStaticNotFound = errors.New("static file not found")
	errStaticRegular  = errors.New("static path is not a regular file")
	errStaticDir      = errors.New("static directory requires a trailing slash")
)

type staticFile struct {
	content io.ReadSeeker
	info    fs.FileInfo
	file    fs.File
}

// close 关闭静态文件句柄，关闭失败时记录原因。
func (f *staticFile) close() {
	if err := f.file.Close(); err != nil {
		slog.Error(fmt.Sprintf("Failed to close a component static file: %v", err), "error", err)
	}
}

// WebUI 提供本次运行的开发静态根目录，或每次请求时选中的已启用 WebUI 包。
// 静态资源允许登录前读取，管理 API 与图标使用 Handler 的认证入口。
func (s *Service) WebUI() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 1. 拒绝保留路径和非法路径，仅接受 GET 请求访问静态资源。
		name := strings.TrimPrefix(r.URL.Path, "/")
		if reservedStaticPath(r.URL.Path) || !validStaticPath(name) {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		// 2. 打开选定的内容，将目录和读取错误映射为 HTTP 响应；成功时从已打开的句柄提供文件。
		file, err := s.webUIContent(r.Context(), name)
		if err != nil {
			var detail *validate.Error
			switch {
			case errors.Is(err, errStaticDir):
				target := *r.URL
				target.Path += "/"
				if target.RawPath != "" {
					target.RawPath += "/"
				}
				http.Redirect(w, r, target.RequestURI(), http.StatusMovedPermanently)
			case errors.Is(err, errNoWebUI):
				http.Error(w, err.Error(), http.StatusServiceUnavailable)
			case errors.As(err, &detail) && detail.Code == pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION:
				http.Error(w, detail.Message, http.StatusServiceUnavailable)
			case errors.Is(err, errStaticNotFound):
				http.NotFound(w, r)
			default:
				staticError(w, err)
			}
			return
		}

		defer file.close()

		// 3. 按实际文件类型协商编码，保留 ServeContent 的条件请求和范围处理。
		media, _, _ := strings.Cut(mime.TypeByExtension(path.Ext(file.info.Name())), ";")
		if strings.HasPrefix(media, "text/") || strings.HasSuffix(media, "+xml") || strings.HasSuffix(media, "+json") || media == "application/json" || media == "application/javascript" || media == "application/xml" {
			w.Header().Add("Vary", "Accept-Encoding")
			if r.Header.Values("Range") == nil && acceptsGzip(r.Header.Values("Accept-Encoding")) {
				writer := &gzipResponseWriter{ResponseWriter: w}
				w = writer
				defer writer.close()
			}
		}
		http.ServeContent(w, r, file.info.Name(), file.info.ModTime(), file.content)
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

// validStaticPath 校验静态文件相对路径，允许站点根和目录尾斜杠。
func validStaticPath(name string) bool {
	if name == "" {
		return true
	}
	return fs.ValidPath(strings.TrimSuffix(name, "/")) && !strings.ContainsAny(name, "\\:\x00")
}

// webUIContent 从开发资源或启用的安装包中打开 WebUI 内容，响应读取已选中的同一句柄。
func (s *Service) webUIContent(ctx context.Context, name string) (*staticFile, error) {
	if s.opt.DevelopmentWebUI != nil {
		return staticContent(s.opt.DevelopmentWebUI, "", name)
	}

	// 1. 采用安装和替换共用的目录锁、组件锁顺序，选定首个已启用的安装版 WebUI。
	// 选包并打开文件后释放，响应始终读取同一句柄。
	s.catalog.Lock()
	defer s.catalog.Unlock()
	installs, err := s.opt.Store.Component.Installs(ctx)
	if err != nil {
		return nil, err
	}
	for _, in := range installs {
		if in.Role != component.RoleWebUI || in.Uninstalled {
			continue
		}
		unlock := s.lock(in.PluginID)
		defer unlock()
		enabled, err := s.opt.Store.Component.Enabled(ctx, in.PluginID)
		if err != nil {
			return nil, err
		}
		if !enabled {
			continue
		}

		// 2. 核对选定安装包的声明及 Admin API 兼容性，再打开其资源目录。
		m, err := s.manifest(ctx, in.PluginID)
		if err != nil {
			return nil, fmt.Errorf("read WebUI manifest: %w", err)
		}
		if m.Role != component.RoleWebUI {
			return nil, errors.New("installed WebUI manifest has a different role")
		}
		if err := packages.CheckWebUIVersion(m); err != nil {
			return nil, err
		}

		root, err := os.OpenRoot(s.directory(in))
		if err != nil {
			return nil, err
		}
		defer root.Close()

		// 3. 先核对已安装的入口文件，再打开请求的资源。
		// 已安装入口损坏应报告安装故障，避免资源请求把缺失静态根当作普通 404。
		index, err := componentresources.StaticStat(root.FS(), m.Assets+"/"+webUIIndex)
		if err != nil {
			return nil, err
		}
		if !index.Mode().IsRegular() {
			return nil, errors.New("installed WebUI index is not a regular file")
		}
		return staticContent(root.FS(), m.Assets+"/", name)
	}

	return nil, errNoWebUI
}

// staticContent 解析静态资源路径并处理目录和首页回退。
func staticContent(fsys fs.FS, prefix, name string) (*staticFile, error) {
	if name == "" {
		return openStaticFile(fsys, prefix+webUIIndex)
	}
	info, err := componentresources.StaticStat(fsys, prefix+strings.TrimSuffix(name, "/"))
	if err == nil {
		if info.IsDir() {
			if !strings.HasSuffix(name, "/") {
				return nil, errStaticDir
			}
			file, err := openStaticFile(fsys, prefix+strings.TrimSuffix(name, "/")+"/"+webUIIndex)
			if errors.Is(err, fs.ErrNotExist) {
				err = errors.Join(errStaticNotFound, err)
			}
			return file, err
		}
		if strings.HasSuffix(name, "/") || !info.Mode().IsRegular() {
			return nil, errStaticNotFound
		}
		return openStaticFile(fsys, prefix+name)
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if path.Ext(path.Base(strings.TrimSuffix(name, "/"))) != "" {
		return nil, errors.Join(errStaticNotFound, err)
	}
	return openStaticFile(fsys, prefix+webUIIndex)
}

// openStaticFile 打开常规静态文件并取得响应所需的元数据。
func openStaticFile(fsys fs.FS, name string) (*staticFile, error) {
	info, err := componentresources.StaticStat(fsys, name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: %q", errStaticRegular, name)
	}
	file, err := fsys.Open(name)
	if err != nil {
		return nil, err
	}
	if content, ok := file.(io.ReadSeeker); ok {
		return &staticFile{content: content, info: info, file: file}, nil
	}
	// shortcut: 开发 FS 不支持 Seek 时整文件缓冲；大资源应使用可 Seek 的文件系统。
	slog.Warn(fmt.Sprintf("Buffering development WebUI file %s because it does not support seeking", name), "path", name)
	body, readErr := io.ReadAll(file)
	if readErr != nil {
		return nil, errors.Join(readErr, file.Close())
	}
	return &staticFile{content: bytes.NewReader(body), info: info, file: file}, nil
}

// icon 验证组件标识并返回已安装包的图标。
func (s *Service) icon(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := validate.PluginID(id); err != nil {
		http.NotFound(w, r)
		return
	}
	file, contentType, err := s.iconContent(r.Context(), id)
	if errors.Is(err, errStaticNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		staticError(w, err)
		return
	}
	defer file.close()
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Security-Policy", iconCSP)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, file.info.Name(), file.info.ModTime(), file.content)
}

// iconContent 在组件锁内按声明打开图标，并确定 HTTP 内容类型。
func (s *Service) iconContent(ctx context.Context, id string) (*staticFile, string, error) {
	// 1. 在组件锁内核对安装记录和图标声明，根据声明的扩展名确定内容类型。
	unlock := s.lock(id)
	defer unlock()
	in, err := s.opt.Store.Component.GetInstall(ctx, id)
	if errors.Is(err, database.ErrNotFound) || err == nil && (in.Uninstalled || in.Source == component.DevelopmentSource) {
		return nil, "", errStaticNotFound
	}
	if err != nil {
		return nil, "", err
	}

	m, err := s.manifest(ctx, id)
	if err != nil {
		return nil, "", err
	}

	contentType := ""
	switch path.Ext(m.Icon) {
	case ".svg":
		contentType = "image/svg+xml"
	case ".png":
		contentType = "image/png"
	case ".webp":
		contentType = "image/webp"
	default:
		return nil, "", errStaticNotFound
	}

	// 2. 从受限的安装目录打开图标，只对存在且为普通文件的图标返回句柄。
	root, err := os.OpenRoot(s.directory(in))
	if err != nil {
		return nil, "", err
	}
	defer root.Close()
	info, err := componentresources.StaticStat(root.FS(), m.Icon)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, componentresources.ErrStaticSymlink) || err == nil && !info.Mode().IsRegular() {
		return nil, "", errStaticNotFound
	}
	if err != nil {
		return nil, "", err
	}
	file, err := openStaticFile(root.FS(), m.Icon)
	return file, contentType, err
}

// staticError 记录静态资源读取失败，向客户端返回通用内部错误。
func staticError(w http.ResponseWriter, err error) {
	slog.Error(fmt.Sprintf("Failed to read a component static file: %v", err), "error", err)
	http.Error(w, "internal server error", http.StatusInternalServerError)
}
