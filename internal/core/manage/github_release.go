package manage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/release"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
)

const githubReleaseLifetime = 10 * time.Minute

type githubPublication struct {
	release.GitHubRelease
	Body string `json:"body"`
}

// githubRelease 让预览与安装共用来源校验；apiBase 决定资产摘要的信任根。
func (s *Service) githubRelease(ctx context.Context, source, apiBase string) (githubPublication, error) {
	var publication githubPublication
	if err := checkRepository(source); err != nil {
		return publication, err
	}
	address := strings.TrimRight(apiBase, "/") + "/repos/" + source + "/releases/latest"
	raw, status, err := s.readGitHubAPI(ctx, address, "application/vnd.github+json")
	if err != nil {
		if status == http.StatusNotFound {
			return publication, errors.Join(&validate.Error{Code: pb.ErrorCode_ERROR_CODE_NOT_FOUND, Message: "GitHub release not found"}, err)
		}
		return publication, err
	}
	if err := json.Unmarshal(raw, &publication); err != nil {
		var field *json.UnmarshalTypeError
		if errors.As(err, &field) && field.Field == "assets.digest" {
			return publication, denied("invalid GitHub asset digest")
		}
		return publication, fmt.Errorf("parse GitHub release: %w", err)
	}
	if err := publication.Validate(source); err != nil {
		return publication, invalid(err.Error())
	}
	return publication, nil
}

// githubReleaseQuery 按 API 基址和仓库区分最新发布。
type githubReleaseQuery struct {
	base, source string
}

// githubReleaseCall 在 done 关闭后共享只读结果，抓取时间从上游完成时起算。
type githubReleaseCall struct {
	done        chan struct{}
	publication githubPublication
	fetchedAt   time.Time
	err         error
}

// cachedGitHubRelease 合并预览请求。每个等待者独立取消，上游沿用下载期限。
func (s *Service) cachedGitHubRelease(ctx context.Context, source, apiBase string, refresh bool) (*githubReleaseCall, error) {
	// 1. 清理到期结果，刷新只替换已完成的查询。
	key := githubReleaseQuery{strings.TrimRight(apiBase, "/"), source}
	s.githubReleaseMu.Lock()
	now := time.Now()
	for k, call := range s.githubReleaseCache {
		if !call.fetchedAt.IsZero() && now.Sub(call.fetchedAt) >= githubReleaseLifetime {
			delete(s.githubReleaseCache, k)
		}
	}
	call := s.githubReleaseCache[key]
	if call == nil || (refresh && !call.fetchedAt.IsZero()) {
		previous := call
		call = &githubReleaseCall{done: make(chan struct{})}
		s.githubReleaseCache[key] = call
		s.running.Go(func() {
			upstream, cancel := s.coreBackgroundContext()
			defer cancel()
			publication, err := s.githubRelease(upstream, source, apiBase)
			s.githubReleaseMu.Lock()
			defer s.githubReleaseMu.Unlock()
			var detail *validate.Error
			notFound := errors.As(err, &detail) && detail.Code == pb.ErrorCode_ERROR_CODE_NOT_FOUND
			if err != nil && !notFound {
				if previous != nil && time.Since(previous.fetchedAt) < githubReleaseLifetime {
					s.githubReleaseCache[key] = previous
				} else {
					delete(s.githubReleaseCache, key)
				}
			}
			call.publication, call.err, call.fetchedAt = publication, err, time.Now().UTC()
			close(call.done)
		})
	}
	s.githubReleaseMu.Unlock()

	// 2. 发起查询的客户端与后来加入的客户端使用相同的等待规则。
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-call.done:
		return call, call.err
	}
}

// githubReleasePreview 读取可安装的 GitHub 发布信息，并返回管理页面需要的预览。
func (s *Service) githubReleasePreview(w http.ResponseWriter, r *http.Request) {
	base, _, err := s.githubEndpoints(InstallRequest{})
	var call *githubReleaseCall
	source := r.URL.Query().Get("source")
	if err == nil {
		call, err = s.cachedGitHubRelease(r.Context(), source, base, r.URL.Query().Get("refresh") == "true")
	}
	if err != nil {
		respond(w, nil, downloadFailure{cause: err})
		return
	}
	publication := call.publication
	w.Header().Set("Cache-Control", "no-store")
	respond(w, struct {
		Repo       string `json:"repo"`
		Version    string `json:"version"`
		ReleaseURL string `json:"release_url"`
		Markdown   string `json:"markdown"`
		FetchedAt  string `json:"fetched_at"`
	}{source, strings.TrimPrefix(publication.Tag, "v"), publication.URL, publication.Body, call.fetchedAt.Format(time.RFC3339Nano)}, nil)
}

// githubReleases 按安装来源汇总最新版本，单个仓库的错误只写入对应条目。
func (s *Service) githubReleases(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")

	// 1. 安装记录按安装顺序返回，同一仓库保留首次出现的写法。
	installs, err := s.opt.Store.Component.Installs(r.Context())
	if err != nil {
		respond(w, nil, err)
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
		if in.Uninstalled || !ok || checkRepository(repo) != nil {
			continue
		}
		key := strings.ToLower(repo)
		if !seen[key] {
			seen[key] = true
			releases[repo] = &summary{}
		}
	}

	// 2. 每个查询独占一个条目，全部完成后由 JSON 编码器按键排序。
	base, _, endpointErr := s.githubEndpoints(InstallRequest{})
	refresh := r.URL.Query().Get("refresh") == "true"
	var queries sync.WaitGroup
	for repo, entry := range releases {
		queries.Go(func() {
			var call *githubReleaseCall
			err := endpointErr
			if err == nil {
				call, err = s.cachedGitHubRelease(r.Context(), repo, base, refresh)
			}
			if err != nil {
				_, entry.Error = errorResponse(downloadFailure{cause: err})
				return
			}
			entry.Version = strings.TrimPrefix(call.publication.Tag, "v")
			entry.ReleaseURL = call.publication.URL
			entry.FetchedAt = call.fetchedAt.Format(time.RFC3339Nano)
		})
	}
	queries.Wait()
	respond(w, map[string]map[string]*summary{"releases": releases}, nil)
}
