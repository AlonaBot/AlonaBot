package packages

import (
	"crypto/rand"
	"errors"
	"mime"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/auth"
	components "github.com/AlonaBot/AlonaBot/internal/core/component"
	"github.com/AlonaBot/AlonaBot/internal/core/component/catalog"
	"github.com/AlonaBot/AlonaBot/internal/core/webhost"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"golang.org/x/text/language"
)

type pageSession struct {
	session, component, revision string
	expires                      time.Time
	items                        []manifest.Page
}

// pageOptions 复用当前管理会话已签发的页面授权地址，清理到期会话。
func (s *HTTPHandler) pageOptions(r *http.Request, authentication *auth.Auth) components.PageOptions {
	options := components.PageOptions{Locales: pageLanguages(r.Header.Get("Accept-Language"))}
	session, expires, ok := authentication.Lookup(r)
	if !ok {
		return options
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
	options.Grant = func(componentID, revision string, items []manifest.Page) string {
		key := grants[componentID+"/"+revision]
		if key == "" {
			key = rand.Text()
			s.pageSessions.Store(key, pageSession{session, componentID, revision, expires, items})
		}
		return key
	}
	return options
}

// ServePage 对直接请求验证管理身份，沙箱子资源沿用签发地址时的有效会话。
func (s *HTTPHandler) ServePage(w http.ResponseWriter, r *http.Request, authentication *auth.Auth) {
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
		if grant.component != id || !authentication.Valid(grant.session) {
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
		if authorized, err = authentication.Authorize(r, r.Header.Clone()); err != nil {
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
	file, err := s.Assets.OpenPage(r.Context(), id, revision, name)
	if err != nil {
		if errors.Is(err, catalog.ErrStaticNotFound) {
			http.NotFound(w, r)
		} else {
			staticError(w, err)
		}
		return
	}
	defer file.Close()
	contentType := mime.TypeByExtension(path.Ext(name))
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", webhost.SandboxCSP)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	http.ServeContent(w, r, name, file.Stat.ModTime(), file.Content)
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
