package component

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/release"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/github"
	"github.com/AlonaBot/AlonaBot/internal/core/packages"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/trust"
)

// prepare 按安装来源取得程序包并执行预检，成功时交付暂存包。
func (s *Archives) prepare(ctx context.Context, req Installation) (_ *packages.Staged, err error) {
	var apiBase, downloadPrefix string
	if req.built == nil {
		apiBase, downloadPrefix, err = s.GitHub.Endpoints(req.GitHubAPIBase, req.GitHubDownloadPrefix)
	}
	defer func() {
		if req.Source != "" && err != nil {
			err = github.DownloadError{Cause: err, Prefix: downloadPrefix}
		}
	}()
	if err != nil {
		return nil, err
	}

	// 1. 下载只写临时文件；预检完成前保留已有组件。
	if req.Source != "" && req.Archive != "" {
		return nil, problem.Invalid("source and local archive are mutually exclusive")
	}
	if req.Source == "" && req.Archive == "" {
		return nil, problem.Invalid("local archive or source is required")
	}
	if req.Ref != "" && !req.Build {
		return nil, problem.Invalid("ref requires a source build")
	}
	staging := filepath.Join(filepath.Dir(s.PackageDir), "staging")
	if err := os.MkdirAll(staging, 0o700); err != nil {
		return nil, err
	}
	input := packages.Input{ID: req.ID, OS: runtime.GOOS, Arch: runtime.GOARCH, ArchivePath: req.Archive}
	var asset release.Download
	if req.built != nil {
		input.ArchivePath, input.Source, input.Version = req.built.Archive, "github.com/"+req.Source, req.built.Version
	} else if req.Source != "" {
		publication, err := s.GitHub.Release(ctx, req.Source, apiBase)
		if err != nil {
			return nil, err
		}
		input.Version = strings.TrimPrefix(publication.Tag, "v")
		if req.newerThan != "" {
			if order := CompareBundledVersions(input.Version, req.newerThan); order == 0 {
				return nil, ErrUpToDate
			} else if order < 0 {
				return nil, problem.Precondition("latest release " + input.Version + " is older than the installed version " + req.newerThan)
			}
		}
		asset, err = publication.Select(runtime.GOOS, runtime.GOARCH)
		if err != nil {
			return nil, &validate.Error{Code: pb.ErrorCode_ERROR_CODE_UNSUPPORTED, Message: err.Error()}
		}
		if err := asset.Validate(req.Source, publication.Tag); err != nil {
			return nil, problem.Denied(err.Error())
		}
		input.ArchivePath, err = s.downloadArchive(ctx, staging, downloadPrefix, asset)
		if err != nil {
			return nil, err
		}
		defer func() {
			if removeErr := os.Remove(input.ArchivePath); removeErr != nil {
				slog.Error("Failed to remove the downloaded component archive", "error", removeErr)
			}
		}()
		input.Source = "github.com/" + req.Source
	}

	// 2. 本地与下载归档共用身份、平台和受控解压检查。
	staged, err := packages.Preflight(input, staging, s.Limits)
	if err != nil {
		return nil, err
	}
	if req.Source != "" && req.built == nil && release.ArchiveName(staged.Manifest) != asset.Name {
		return nil, errors.Join(problem.Invalid("archive name does not match the package manifest"), staged.Discard())
	}
	if req.ID != "" && trust.Source(req.ID) != "" && !trust.MatchesSource(req.ID, staged.Manifest.Source) {
		return nil, errors.Join(problem.Denied("package source differs from the official component repository"), staged.Discard())
	}
	for _, warning := range staged.Warnings {
		slog.Warn(fmt.Sprintf("Component %s has a package manifest warning: %s", staged.Manifest.ID, warning), "plugin_id", staged.Manifest.ID, "warning", warning)
	}
	return staged, nil
}

// downloadArchive 下载发布归档并校验摘要，失败时清理未完成文件。
func (s *Archives) downloadArchive(ctx context.Context, staging, prefix string, asset release.Download) (_ string, err error) {
	// 1. 摘要由已选 API 基址提供；镜像只能提供与该摘要一致的归档。
	expected, err := github.ParseAssetSHA256(asset.Digest, prefix != "")
	if err != nil {
		return "", err
	}

	// 2. 在同一请求期限内下载、验证并关闭归档，失败时清理暂存文件。
	file, err := os.CreateTemp(staging, "download-*.tar.gz")
	if err != nil {
		return "", err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.Remove(file.Name()))
		}
	}()
	digest := sha256.New()
	var dest io.Writer = file
	if expected != nil {
		dest = io.MultiWriter(file, digest)
	}
	n, _, err := s.GitHub.CopyArchive(ctx, prefix, asset.URL, dest, s.Limits.MaxArchiveBytes)
	if err := errors.Join(err, file.Close()); err != nil {
		return "", err
	}
	if expected != nil && !bytes.Equal(expected, digest.Sum(nil)) {
		return "", problem.Denied("archive digest does not match the GitHub asset")
	}
	if n != asset.Size {
		return "", problem.Invalid("archive size does not match the GitHub asset")
	}
	if expected == nil {
		slog.Warn("GitHub asset has no digest; verified archive size only", "url", asset.URL)
	}
	return file.Name(), nil
}
