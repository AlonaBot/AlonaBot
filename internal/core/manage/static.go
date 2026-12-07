package manage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
)

// AdminAPIMajor 标识当前管理 HTTP 契约的主版本。
const AdminAPIMajor uint32 = 1

const (
	webUIIndex = "index.html"
	iconCSP    = "sandbox; default-src 'none'; style-src 'unsafe-inline'"
)

var (
	errNoWebUI        = errors.New("no enabled WebUI; use alonabot install to install a WebUI component")
	errStaticNotFound = errors.New("static file not found")
	errStaticSymlink  = errors.New("static path is a symbolic link")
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

// checkWebUIVersion 核对 WebUI 声明支持当前 Core Admin API 主版本。
func checkWebUIVersion(m *manifest.Manifest) error {
	if m.Role == manifest.RoleWebUI && (AdminAPIMajor < m.AdminAPIMinMajor || AdminAPIMajor > m.AdminAPIMaxMajor) {
		return precondition(fmt.Sprintf("Core Admin API major %d is outside WebUI supported range [%d, %d]", AdminAPIMajor, m.AdminAPIMinMajor, m.AdminAPIMaxMajor))
	}
	return nil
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
		http.ServeContent(w, r, file.info.Name(), file.info.ModTime(), file.content)
	})
}

// reservedStaticPath 检查路径是否属于 Core 保留的路由命名空间。
func reservedStaticPath(p string) bool {
	for _, prefix := range []string{"/api", "/plugins", "/media", "/admin", "/healthz", "/internal", "/auth"} {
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
	installs, err := s.opt.Store.Installs(ctx)
	if err != nil {
		return nil, err
	}
	for _, in := range installs {
		if in.Role != state.RoleWebUI || in.Uninstalled {
			continue
		}
		unlock := s.lock(in.PluginID)
		defer unlock()
		enabled, err := s.opt.Store.Enabled(ctx, in.PluginID)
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
		if m.Role != state.RoleWebUI {
			return nil, errors.New("installed WebUI manifest has a different role")
		}
		if err := checkWebUIVersion(m); err != nil {
			return nil, err
		}

		root, err := os.OpenRoot(s.directory(in))
		if err != nil {
			return nil, err
		}
		defer root.Close()

		// 3. 先核对已安装的入口文件，再打开请求的资源。
		// 已安装入口损坏应报告安装故障，避免资源请求把缺失静态根当作普通 404。
		index, err := staticStat(root.FS(), m.Assets+"/"+webUIIndex)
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
	info, err := staticStat(fsys, prefix+strings.TrimSuffix(name, "/"))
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

// staticStat 在打开文件前逐级拒绝链接，保留实际 I/O 错误供响应层记录。
func staticStat(fsys fs.FS, name string) (fs.FileInfo, error) {
	if err := manifest.ValidateRelPath(name); err != nil {
		return nil, err
	}
	var info fs.FileInfo
	for i := 0; i <= len(name); i++ {
		if i < len(name) && name[i] != '/' {
			continue
		}
		var err error
		info, err = fs.Lstat(fsys, name[:i])
		if err != nil {
			return nil, err
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return nil, fmt.Errorf("%w: %q", errStaticSymlink, name[:i])
		}
	}
	return info, nil
}

// openStaticFile 打开常规静态文件并取得响应所需的元数据。
func openStaticFile(fsys fs.FS, name string) (*staticFile, error) {
	info, err := staticStat(fsys, name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("static path %q is not a regular file", name)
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
	in, err := s.opt.Store.GetInstall(ctx, id)
	if errors.Is(err, state.ErrNotFound) || err == nil && (in.Uninstalled || in.Source == state.DevelopmentSource) {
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
	info, err := staticStat(root.FS(), m.Icon)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, errStaticSymlink) || err == nil && !info.Mode().IsRegular() {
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
