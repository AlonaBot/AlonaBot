// Package preferences 提供全局设置与下载策略的管理入口。
package preferences

import (
	"net/http"

	"github.com/AlonaBot/AlonaBot/internal/api/internal/response"
	coreprefs "github.com/AlonaBot/AlonaBot/internal/core/preferences"
	"github.com/AlonaBot/AlonaBot/internal/shared/httpapi"
)

// githubRoutes 注册 GitHub 发布预览与下载设置入口。
func (s *Handler) githubRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+httpapi.Prefix+"/core/github/release", s.githubReleasePreview)
	mux.HandleFunc("GET "+httpapi.Prefix+"/core/github/releases", s.githubReleases)

	mux.HandleFunc("GET "+httpapi.Prefix+"/core/github", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		response.Respond(w, s.Service.GitHubSettings(), nil)
	})

	mux.HandleFunc("PUT "+httpapi.Prefix+"/core/github", func(w http.ResponseWriter, r *http.Request) {
		var request coreprefs.GitHubSettingsUpdate
		if err := response.Decode(r, &request); err != nil {
			response.Respond(w, nil, err)
			return
		}
		response.Respond(w, struct{}{}, s.Service.UpdateGitHubSettings(request))
	})
}
