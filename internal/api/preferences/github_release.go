package preferences

import (
	"net/http"

	"github.com/AlonaBot/AlonaBot/internal/api/internal/response"
)

// githubReleasePreview 读取可安装的 GitHub 发布信息，并返回管理页面需要的预览。
func (s *Handler) githubReleasePreview(w http.ResponseWriter, r *http.Request) {
	preview, err := s.Service.GitHubReleasePreview(r.Context(), r.URL.Query().Get("source"), r.URL.Query().Get("refresh") == "true")
	if err != nil {
		response.Respond(w, nil, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	response.Respond(w, preview, nil)
}

// githubReleases 按安装来源汇总最新版本，单个仓库的错误只写入对应条目。
func (s *Handler) githubReleases(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")

	entries, err := s.Service.GitHubReleases(r.Context(), r.URL.Query().Get("refresh") == "true")
	if err != nil {
		response.Respond(w, nil, err)
		return
	}
	type summary struct {
		Version    string `json:"version,omitempty"`
		ReleaseURL string `json:"release_url,omitempty"`
		FetchedAt  string `json:"fetched_at,omitempty"`
		Error      any    `json:"error,omitempty"`
	}
	releases := make(map[string]*summary, len(entries))
	for repo, entry := range entries {
		item := &summary{
			Version:    entry.Version,
			ReleaseURL: entry.ReleaseURL,
			FetchedAt:  entry.FetchedAt,
		}
		if entry.Err != nil {
			_, item.Error = response.ErrorResponse(entry.Err)
		}
		releases[repo] = item
	}
	response.Respond(w, map[string]map[string]*summary{"releases": releases}, nil)
}
