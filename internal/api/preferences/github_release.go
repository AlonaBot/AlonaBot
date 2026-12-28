package preferences

import (
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/api/internal/response"
	"github.com/AlonaBot/AlonaBot/internal/core/github"
	"github.com/AlonaBot/AlonaBot/internal/shared/adminapi"
)

// githubReleasePreview 读取可安装的 GitHub 发布信息，并返回管理页面需要的预览。
func (s *Handler) githubReleasePreview(w http.ResponseWriter, r *http.Request) {
	base, _, err := s.GitHub.Endpoints(adminapi.InstallRequest{})
	var call *github.ReleaseCall
	source := r.URL.Query().Get("source")
	if err == nil {
		call, err = s.GitHub.CachedRelease(r.Context(), source, base, r.URL.Query().Get("refresh") == "true")
	}
	if err != nil {
		response.Respond(w, nil, github.DownloadError{Cause: err})
		return
	}
	publication := call.Publication
	w.Header().Set("Cache-Control", "no-store")
	response.Respond(w, struct {
		Repo       string `json:"repo"`
		Version    string `json:"version"`
		ReleaseURL string `json:"release_url"`
		Markdown   string `json:"markdown"`
		FetchedAt  string `json:"fetched_at"`
	}{source, strings.TrimPrefix(publication.Tag, "v"), publication.URL, publication.Body, call.FetchedAt.Format(time.RFC3339Nano)}, nil)
}

// githubReleases 按安装来源汇总最新版本，单个仓库的错误只写入对应条目。
func (s *Handler) githubReleases(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")

	// 1. 安装记录按安装顺序返回，同一仓库保留首次出现的写法。
	installs, err := s.Store.Component.Installs(r.Context())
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
	releases := make(map[string]*summary)
	seen := make(map[string]bool)
	for _, in := range installs {
		repo, ok := strings.CutPrefix(in.Source, "github.com/")
		if in.Uninstalled || !ok || github.CheckRepository(repo) != nil {
			continue
		}
		key := strings.ToLower(repo)
		if !seen[key] {
			seen[key] = true
			releases[repo] = &summary{}
		}
	}

	// 2. 每个查询独占一个条目，全部完成后由 JSON 编码器按键排序。
	base, _, endpointErr := s.GitHub.Endpoints(adminapi.InstallRequest{})
	refresh := r.URL.Query().Get("refresh") == "true"
	var queries sync.WaitGroup
	for repo, entry := range releases {
		queries.Go(func() {
			var call *github.ReleaseCall
			err := endpointErr
			if err == nil {
				call, err = s.GitHub.CachedRelease(r.Context(), repo, base, refresh)
			}
			if err != nil {
				_, entry.Error = response.ErrorResponse(github.DownloadError{Cause: err})
				return
			}
			entry.Version = strings.TrimPrefix(call.Publication.Tag, "v")
			entry.ReleaseURL = call.Publication.URL
			entry.FetchedAt = call.FetchedAt.Format(time.RFC3339Nano)
		})
	}
	queries.Wait()
	response.Respond(w, map[string]map[string]*summary{"releases": releases}, nil)
}
