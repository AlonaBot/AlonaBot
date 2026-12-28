// Package preferences 提供全局设置与下载策略的管理入口。
package preferences

import (
	"encoding/json"
	"net/http"

	"github.com/AlonaBot/AlonaBot/internal/api/internal/response"
	"github.com/AlonaBot/AlonaBot/internal/core/config/apply"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/shared/adminapi"
	"github.com/AlonaBot/AlonaBot/internal/shared/configenv"
)

// githubSettings 是 GitHub 镜像设置的管理 API 表示。
type githubSettings struct {
	APIBase        string          `json:"github_api_base"`
	DownloadPrefix string          `json:"github_download_prefix"`
	Token          map[string]bool `json:"github_token"`
}

// githubRoutes 注册 GitHub 发布预览与下载设置入口。
func (s *Handler) githubRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+adminapi.Prefix+"/core/github/release", s.githubReleasePreview)
	mux.HandleFunc("GET "+adminapi.Prefix+"/core/github/releases", s.githubReleases)

	mux.HandleFunc("GET "+adminapi.Prefix+"/core/github", func(w http.ResponseWriter, r *http.Request) {
		current := s.Settings.Settings()
		w.Header().Set("Cache-Control", "no-store")
		response.Respond(w, githubSettings{current.GitHubAPIBase, current.GitHubDownloadPrefix, apply.SecretState(current.GitHubToken())}, nil)
	})

	mux.HandleFunc("PUT "+adminapi.Prefix+"/core/github", func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			APIBase        *string         `json:"github_api_base"`
			DownloadPrefix *string         `json:"github_download_prefix"`
			Token          json.RawMessage `json:"github_token"`
		}
		if err := response.Decode(r, &request); err != nil {
			response.Respond(w, nil, err)
			return
		}
		if request.APIBase == nil || request.DownloadPrefix == nil {
			response.Respond(w, nil, problem.Invalid("github_api_base and github_download_prefix are required"))
			return
		}
		if err := settings.ValidateGitHubEndpoint(*request.APIBase, false); err != nil {
			response.Respond(w, nil, problem.Invalid("github_api_base: "+err.Error()))
			return
		}
		if err := settings.ValidateGitHubEndpoint(*request.DownloadPrefix, true); err != nil {
			response.Respond(w, nil, problem.Invalid("github_download_prefix: "+err.Error()))
			return
		}

		var token *string
		if request.Token != nil {
			if err := json.Unmarshal(request.Token, &token); err != nil {
				response.Respond(w, nil, problem.Invalid("github_token must be a string or null"))
				return
			}
			if token != nil {
				if _, err := configenv.ExpandString(*token); err != nil {
					response.Respond(w, nil, err)
					return
				}
			}
		}
		err := s.Settings.Update(func(doc *settings.Document) error {
			if err := doc.Set([]string{"github_api_base"}, *request.APIBase); err != nil {
				return err
			}
			if err := doc.Set([]string{"github_download_prefix"}, *request.DownloadPrefix); err != nil {
				return err
			}
			if request.Token == nil {
				return nil
			}
			if token == nil {
				return doc.Delete([]string{"github_token"})
			}
			return doc.Set([]string{"github_token"}, *token)
		})
		response.Respond(w, struct{}{}, err)
	})
}
