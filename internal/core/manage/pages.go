package manage

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/i18n"
	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/componentresources"
	"github.com/AlonaBot/AlonaBot/internal/core/adminauth"
	"github.com/AlonaBot/AlonaBot/internal/core/packages"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"github.com/AlonaBot/AlonaBot/internal/core/webhost"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"golang.org/x/text/language"
)

// pagePrefix 避开 WebUI 自身的 /pages/ 前端路由。
const pagePrefix = "/plugin-pages/"

type page struct {
	ComponentID string `json:"component_id"`
	ID          string `json:"id"`
	Title       string `json:"title"`
	Icon        string `json:"icon,omitempty"`
	Entry       string `json:"entry"`
}

// pageSource 从同一份开发描述或不可变安装包取得页面声明和代次。
func (s *Service) pageSource(ctx context.Context, in component.Install) (*manifest.Manifest, fs.FS, map[string][]byte, string, error) {
	if in.Source == component.DevelopmentSource && s.opt.DevelopmentPages != nil {
		m, root, files, revision := s.opt.DevelopmentPages(in.PluginID)
		if m == nil {
			return nil, nil, nil, "", errStaticNotFound
		}
		return m, root, files, revision, nil
	}
	m, err := s.manifest(ctx, in.PluginID)
	if err != nil || m.Pages == nil || in.Source == component.DevelopmentSource {
		return m, nil, nil, "", err
	}
	return m, nil, nil, packages.DirectoryName(in.Version, in.BuildDigest), nil
}

// pages 保持清单顺序，翻译按页面 ID 查找。翻译损坏时沿用源标题，不影响组件列表。
func (s *Service) pages(in component.Install, p *manifest.Pages, files map[string][]byte, revision string, request pageRequest) []page {
	if in.Source != component.DevelopmentSource && len(request.locales) > 0 {
		var err error
		if files, err = installedTranslations(s.directory(in)); err != nil {
			slog.Error(fmt.Sprintf("Failed to read page translations for component %s: %v", in.PluginID, err), "plugin_id", in.PluginID, "error", err)
		}
	}
	catalog, problems := i18n.Parse(files)
	if len(problems) > 0 {
		catalog = nil
		slog.Error(fmt.Sprintf("Invalid page translations for component %s: %v", in.PluginID, problems), "plugin_id", in.PluginID)
	}
	if request.session != "" {
		key := request.grants[in.PluginID+"/"+revision]
		if key == "" {
			key = rand.Text()
			s.pageSessions.Store(key, pageSession{request.session, in.PluginID, revision, request.expires, p.Items})
		}
		revision = key
	}
	base := pagePrefix + in.PluginID + "/" + revision + "/"
	result := make([]page, 0, len(p.Items))
	for _, item := range p.Items {
		row := page{ComponentID: in.PluginID, ID: item.ID, Title: item.Title, Entry: (&url.URL{Path: base + item.Entry}).EscapedPath()}
		if item.Icon != "" {
			row.Icon = (&url.URL{Path: base + item.Icon}).EscapedPath()
		}
		if catalog != nil {
			row.Title = catalog.TranslatePage(request.locales, item.ID, item.Title)
		}
		result = append(result, row)
	}
	return result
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
func (s *Service) pageRequest(r *http.Request, auth *adminauth.Auth) pageRequest {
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

// servePage 对直接请求验证管理身份，沙箱子资源沿用签发地址时的有效会话。
func (s *Service) servePage(w http.ResponseWriter, r *http.Request, auth *adminauth.Auth) {
	// 1. 保留原始文件路径，拒绝目录请求和越界路径。
	id, rest, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, pagePrefix), "/")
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
		if errors.Is(err, errStaticNotFound) || errors.Is(err, componentresources.ErrStaticSymlink) ||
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
func (s *Service) pageFile(ctx context.Context, id, revision, name string) (*staticFile, error) {
	unlock := s.lock(id)
	defer unlock()
	in, err := s.opt.Store.Component.GetInstall(ctx, id)
	if err != nil {
		return nil, err
	}
	if in.Uninstalled {
		return nil, errStaticNotFound
	}
	enabled, err := s.opt.Store.Component.Enabled(ctx, id)
	if err != nil {
		return nil, err
	}
	if !enabled {
		return nil, errStaticNotFound
	}
	m, root, _, current, err := s.pageSource(ctx, in)
	if err != nil {
		return nil, err
	}
	if m.Pages == nil || current != revision {
		return nil, errStaticNotFound
	}
	if in.Source != component.DevelopmentSource {
		dir, err := os.OpenRoot(s.directory(in))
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
