package preferences

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/core/config/apply"
	"github.com/AlonaBot/AlonaBot/internal/core/github"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/shared/configenv"
)

// GitHubSettings 表示 GitHub 镜像与令牌状态的管理视图。
type GitHubSettings struct {
	APIBase        string          `json:"github_api_base"`
	DownloadPrefix string          `json:"github_download_prefix"`
	Token          map[string]bool `json:"github_token"`
}

// GitHubSettingsUpdate 表示待更新的 GitHub 镜像地址与可选令牌。
type GitHubSettingsUpdate struct {
	APIBase        *string         `json:"github_api_base"`
	DownloadPrefix *string         `json:"github_download_prefix"`
	Token          json.RawMessage `json:"github_token"`
}

// GitHubReleasePreview 表示单个 GitHub 仓库最新发布的预览内容。
type GitHubReleasePreview struct {
	Repo       string `json:"repo"`
	Version    string `json:"version"`
	ReleaseURL string `json:"release_url"`
	Markdown   string `json:"markdown"`
	FetchedAt  string `json:"fetched_at"`
}

// GitHubReleaseEntry 表示批量查询中单个 GitHub 仓库的最新版本或下载错误。
type GitHubReleaseEntry struct {
	Version    string
	ReleaseURL string
	FetchedAt  string
	Err        error
}

// GitHubSettings 读取当前的 GitHub 镜像设置与令牌设置状态。
func (s *Service) GitHubSettings() GitHubSettings {
	current := s.Settings.Settings()
	return GitHubSettings{
		APIBase:        current.GitHubAPIBase,
		DownloadPrefix: current.GitHubDownloadPrefix,
		Token:          apply.SecretState(current.GitHubToken()),
	}
}

// UpdateGitHubSettings 校验并持久化 GitHub 接口地址、下载前缀及可选令牌。
func (s *Service) UpdateGitHubSettings(request GitHubSettingsUpdate) error {
	if request.APIBase == nil || request.DownloadPrefix == nil {
		return problem.Invalid("github_api_base and github_download_prefix are required")
	}
	if err := settings.ValidateGitHubEndpoint(*request.APIBase, false); err != nil {
		return problem.Invalid("github_api_base: " + err.Error())
	}
	if err := settings.ValidateGitHubEndpoint(*request.DownloadPrefix, true); err != nil {
		return problem.Invalid("github_download_prefix: " + err.Error())
	}

	var token *string
	if request.Token != nil {
		if err := json.Unmarshal(request.Token, &token); err != nil {
			return problem.Invalid("github_token must be a string or null")
		}
		if token != nil {
			if _, err := configenv.ExpandString(*token); err != nil {
				return err
			}
		}
	}
	return s.Settings.Update(func(doc *settings.Document) error {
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
}

// GitHubReleasePreview 读取指定 GitHub 仓库的最新可安装版本与发布说明。
func (s *Service) GitHubReleasePreview(ctx context.Context, source string, refresh bool) (GitHubReleasePreview, error) {
	base, _, err := s.GitHub.Endpoints(nil, nil)
	var call *github.ReleaseCall
	if err == nil {
		call, err = s.GitHub.CachedRelease(ctx, source, base, refresh)
	}
	if err != nil {
		return GitHubReleasePreview{}, github.DownloadError{Cause: err}
	}
	publication := call.Publication
	return GitHubReleasePreview{
		Repo:       source,
		Version:    strings.TrimPrefix(publication.Tag, "v"),
		ReleaseURL: publication.URL,
		Markdown:   publication.Body,
		FetchedAt:  call.FetchedAt.Format(time.RFC3339Nano),
	}, nil
}

// GitHubReleases 按已安装组件来源并发汇总 GitHub 仓库最新版本，单个仓库的错误保存在对应条目。
func (s *Service) GitHubReleases(ctx context.Context, refresh bool) (map[string]*GitHubReleaseEntry, error) {
	// 1. 安装记录按安装顺序返回，同一仓库保留首次出现的写法。
	installs, err := s.Store.Installs(ctx)
	if err != nil {
		return nil, err
	}
	releases := make(map[string]*GitHubReleaseEntry)
	seen := make(map[string]bool)
	for _, in := range installs {
		repo, ok := strings.CutPrefix(in.Source, "github.com/")
		if in.Uninstalled || !ok || github.CheckRepository(repo) != nil {
			continue
		}
		key := strings.ToLower(repo)
		if !seen[key] {
			seen[key] = true
			releases[repo] = &GitHubReleaseEntry{}
		}
	}

	// 2. 每个查询独占一个条目，并发完成后返回全部结果。
	base, _, endpointErr := s.GitHub.Endpoints(nil, nil)
	var queries sync.WaitGroup
	for repo, entry := range releases {
		queries.Go(func() {
			var call *github.ReleaseCall
			err := endpointErr
			if err == nil {
				call, err = s.GitHub.CachedRelease(ctx, repo, base, refresh)
			}
			if err != nil {
				entry.Err = github.DownloadError{Cause: err}
				return
			}
			entry.Version = strings.TrimPrefix(call.Publication.Tag, "v")
			entry.ReleaseURL = call.Publication.URL
			entry.FetchedAt = call.FetchedAt.Format(time.RFC3339Nano)
		})
	}
	queries.Wait()
	return releases, nil
}
