package packages

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/adminauth"
	components "github.com/AlonaBot/AlonaBot/internal/core/component"
	"github.com/AlonaBot/AlonaBot/internal/core/component/catalog"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"github.com/AlonaBot/AlonaBot/internal/core/webhost"
	"github.com/AlonaBot/AlonaBot/internal/shared/adminapi"
	"github.com/AlonaBot/AlonaBot/internal/shared/componentresources"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"golang.org/x/text/language"
)

// pages 为当前认证会话复用或签发页面资源地址。
func (s *Handler) pages(request pageRequest) components.PageLinks {
	return func(in component.Install, p *manifest.Pages, files map[string][]byte, revision string) []adminapi.Page {
		if in.Source != component.DevelopmentSource && len(request.locales) > 0 {
			var err error
			if files, err = catalog.InstalledTranslations(s.Catalog.Directory(in)); err != nil {
				slog.Error(fmt.Sprintf("Failed to read page translations for component %s: %v", in.PluginID, err), "plugin_id", in.PluginID, "error", err)
			}
		}
		if request.session != "" {
			key := request.grants[in.PluginID+"/"+revision]
			if key == "" {
				key = rand.Text()
				s.pageSessions.Store(key, pageSession{request.session, in.PluginID, revision, request.expires, p.Items})
			}
			revision = key
		}
		return components.Links(in, p, files, revision, request.locales)
	}
}

type pageRequest struct {
	locales []string
	session string
	expires time.Time
	grants  map[string]string
}

type pageSession struct {
	session, component, revision string
	expires                      time.Time
	items                        []manifest.Page
}

// pageRequest 复用当前管理会话已签发的资源地址，清理到期会话。
func (s *Handler) pageRequest(r *http.Request, auth *adminauth.Auth) pageRequest {
	request := pageRequest{locales: pageLanguages(r.Header.Get("Accept-Language"))}
	session, expires, ok := auth.Lookup(r)
	if !ok {
		return request
	}
	now := time.Now()
	grants := make(map[string]string)
	s.pageSessions.Range(func(key, value any) bool {
		grant := value.(pageSession)
		if !now.Before(grant.expires) {
			s.pageSessions.Delete(key)
		} else if grant.session == session {
			grants[grant.component+"/"+grant.revision] = key.(string)
		}
		return true
	})
	request.session, request.expires, request.grants = session, expires, grants
	return request
}

// ServePage 对直接请求验证管理身份，沙箱子资源沿用签发地址时的有效会话。
func (s *Handler) ServePage(w http.ResponseWriter, r *http.Request, auth *adminauth.Auth) {
	// 1. 保留原始文件路径，拒绝目录请求和越界路径。
	id, rest, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, components.PagePrefix), "/")
	revision, name, _ := strings.Cut(rest, "/")
	if _, err := validate.PluginID(id); err != nil || revision == "" || manifest.ValidateRelPath(name) != nil {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// 2. 地址只授权浏览器加载子资源，直接打开文档仍需管理凭证。
	authorized := false
	if value, ok := s.pageSessions.Load(revision); ok {
		grant := value.(pageSession)
		if grant.component != id || !auth.Valid(grant.session) {
			http.NotFound(w, r)
			return
		}
		revision = grant.revision
		switch r.Header.Get("Sec-Fetch-Dest") {
		case "script", "style", "image", "font", "audio", "video", "track", "worker", "empty":
			authorized = !slices.ContainsFunc(grant.items, func(item manifest.Page) bool { return item.Entry == name })
		}
	}
	if !authorized {
		var err error
		if authorized, err = auth.Authorize(r, r.Header.Clone()); err != nil {
			staticError(w, err)
			return
		}
	}
	if !authorized {
		w.Header().Set(wire.HeaderAuthFailure, "1")
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	// 3. 持锁核对当前发布并打开文件，传输期间只持有文件句柄。
	file, err := s.pageFile(r.Context(), id, revision, name)
	if err != nil {
		if errors.Is(err, catalog.ErrStaticNotFound) || errors.Is(err, componentresources.ErrStaticSymlink) ||
			errors.Is(err, errStaticRegular) || errors.Is(err, fs.ErrNotExist) || errors.Is(err, database.ErrNotFound) {
			http.NotFound(w, r)
		} else {
			staticError(w, err)
		}
		return
	}
	defer file.close()
	contentType := mime.TypeByExtension(path.Ext(name))
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", webhost.SandboxCSP)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	http.ServeContent(w, r, name, file.info.ModTime(), file.content)
}

// pageFile 只读安装状态和资源，不进入组件调用或唤醒路径。
func (s *Handler) pageFile(ctx context.Context, id, revision, name string) (*staticFile, error) {
	unlock := s.Locks.Lock(id)
	defer unlock()
	in, err := s.Store.Component.GetInstall(ctx, id)
	if err != nil {
		return nil, err
	}
	if in.Uninstalled {
		return nil, catalog.ErrStaticNotFound
	}
	enabled, err := s.Store.Component.Enabled(ctx, id)
	if err != nil {
		return nil, err
	}
	if !enabled {
		return nil, catalog.ErrStaticNotFound
	}
	m, root, _, current, err := s.Catalog.PageSource(ctx, in)
	if err != nil {
		return nil, err
	}
	if m.Pages == nil || current != revision {
		return nil, catalog.ErrStaticNotFound
	}
	if in.Source != component.DevelopmentSource {
		dir, err := os.OpenRoot(s.Catalog.Directory(in))
		if err != nil {
			return nil, err
		}
		defer func() {
			if err := dir.Close(); err != nil {
				slog.Error(fmt.Sprintf("Failed to close the page root of component %s: %v", id, err), "plugin_id", id, "error", err)
			}
		}()
		root = dir.FS()
	}
	return openStaticFile(root, m.Pages.Dir+"/"+name)
}

// pageLanguages 将 Accept-Language 解析为按偏好排序的语言标签。
func pageLanguages(header string) []string {
	tags, _, err := language.ParseAcceptLanguage(header)
	if err != nil {
		return nil
	}
	locales := make([]string, 0, len(tags))
	for _, tag := range tags {
		locales = append(locales, tag.String())
	}
	return locales
}
