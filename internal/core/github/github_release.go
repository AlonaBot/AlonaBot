package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/release"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
)

const githubReleaseLifetime = 10 * time.Minute

// Publication 描述 GitHub 返回的发行记录与可下载资产。
type Publication struct {
	release.GitHubRelease
	Body string `json:"body"`
}

// Release 让预览与安装共用来源校验；apiBase 决定资产摘要的信任根。
func (s *Client) Release(ctx context.Context, source, apiBase string) (Publication, error) {
	var publication Publication
	if err := CheckRepository(source); err != nil {
		return publication, err
	}
	address := strings.TrimRight(apiBase, "/") + "/repos/" + source + "/releases/latest"
	raw, status, err := s.ReadAPI(ctx, address, "application/vnd.github+json")
	if err != nil {
		if status == http.StatusNotFound {
			return publication, errors.Join(&validate.Error{Code: pb.ErrorCode_ERROR_CODE_NOT_FOUND, Message: "GitHub release not found"}, err)
		}
		return publication, err
	}
	if err := json.Unmarshal(raw, &publication); err != nil {
		var field *json.UnmarshalTypeError
		if errors.As(err, &field) && field.Field == "assets.digest" {
			return publication, problem.Denied("invalid GitHub asset digest")
		}
		return publication, fmt.Errorf("parse GitHub release: %w", err)
	}
	if err := publication.Validate(source); err != nil {
		return publication, problem.Invalid(err.Error())
	}
	return publication, nil
}

// githubReleaseQuery 按 API 基址和仓库区分最新发布。
type githubReleaseQuery struct {
	base, source string
}

// ReleaseCall 在 done 关闭后共享只读结果，抓取时间从上游完成时起算。
type ReleaseCall struct {
	done        chan struct{}
	Publication Publication
	FetchedAt   time.Time
	err         error
}

// CachedRelease 合并预览请求。每个等待者独立取消，上游沿用下载期限。
func (s *Client) CachedRelease(ctx context.Context, source, apiBase string, refresh bool) (*ReleaseCall, error) {
	// 1. 清理到期结果，刷新只替换已完成的查询。
	key := githubReleaseQuery{strings.TrimRight(apiBase, "/"), source}
	s.githubReleaseMu.Lock()
	now := time.Now()
	for k, call := range s.githubReleaseCache {
		if !call.FetchedAt.IsZero() && now.Sub(call.FetchedAt) >= githubReleaseLifetime {
			delete(s.githubReleaseCache, k)
		}
	}
	call := s.githubReleaseCache[key]
	if call == nil || (refresh && !call.FetchedAt.IsZero()) {
		previous := call
		call = &ReleaseCall{done: make(chan struct{})}
		s.githubReleaseCache[key] = call
		s.Running.Go(func() {
			upstream, cancel := s.CoreBackgroundContext()
			defer cancel()
			publication, err := s.Release(upstream, source, apiBase)
			s.githubReleaseMu.Lock()
			defer s.githubReleaseMu.Unlock()
			var detail *validate.Error
			notFound := errors.As(err, &detail) && detail.Code == pb.ErrorCode_ERROR_CODE_NOT_FOUND
			if err != nil && !notFound {
				if previous != nil && time.Since(previous.FetchedAt) < githubReleaseLifetime {
					s.githubReleaseCache[key] = previous
				} else {
					delete(s.githubReleaseCache, key)
				}
			}
			call.Publication, call.err, call.FetchedAt = publication, err, time.Now().UTC()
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
