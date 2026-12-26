package manage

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
	"regexp"
	"runtime"
	"strings"
	"sync"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/release"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/packages"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"github.com/AlonaBot/AlonaBot/internal/core/trust"
)

// InstallRequest 指定本地归档，或由 Core 下载的 GitHub 来源。
type InstallRequest struct {
	Expected             *InstallTarget `json:",omitempty"`
	RecommendedVersion   string         `json:",omitempty"`                       // 选装预览时比较适配器的实际版本。
	GitHubAPIBase        *string        `json:"github_api_base,omitempty"`        // nil 沿用 Core 设置，空串使用官方 API。
	GitHubDownloadPrefix *string        `json:"github_download_prefix,omitempty"` // nil 沿用 Core 设置，空串直连原资产。
	Archive              string
	Source               string // GitHub 的 owner/repo；本地安装时留空。
	ID                   string // 自动预装时指定期望的组件身份。
	Replace, Confirm     bool
	Build                bool   // 从 Source 的源码构建，而不是下载最新 Release 资产。
	Ref                  string // 构建的分支、标签或提交；空串为默认分支。仅用于 Build。

	preview    bool         // 只由安装预览端点设置。
	built      *builtSource // Install 与 Update 在取得目录锁之前完成的构建产物。
	log        io.Writer    // 源码构建日志；nil 时丢弃。
	invocation bool         // 固定服务立即尝试管理锁，避免与调用方排空互等。
	newerThan  string       // 仅接受高于此版本的 GitHub 发布；空串不比较。
}

// errUpToDate 表示来源的最新发布就是已安装版本。
var errUpToDate = precondition("component is up to date")

var repositoryName = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)

// Install 先完成下载与预检，再确认信任及同类替换，最后登记不可变安装包。
func (s *Service) Install(ctx context.Context, req InstallRequest) (result Package, err error) {
	defer finish(&err)
	doneWork, err := s.lifecycle.tryBeginWork()
	if err != nil {
		return result, err
	}
	defer doneWork()

	// 1. 在目录锁外完成可选的源码构建，避免阻塞其他管理操作。
	commit := ""
	if req.Build {
		if req.built, err = s.buildSource(ctx, req, req.buildLog()); err != nil {
			return result, err
		}
		defer func() { err = errors.Join(err, req.built.remove()) }()
		commit = req.built.commit
	}

	// 2. 按目录、实例、组件的顺序取得管理锁，并核对包的安装身份。
	if !req.lock(&s.catalog) {
		return result, precondition("component management is in progress")
	}
	defer s.catalog.Unlock()
	var staged *packages.Staged
	sourcePreview := req.Build && req.preview
	if sourcePreview {
		staged = &packages.Staged{Manifest: req.built.project}
	} else {
		staged, err = s.prepare(ctx, req)
		if err != nil {
			return result, err
		}
		defer func() { err = errors.Join(err, staged.Discard()) }()
	}
	m := staged.Manifest
	if req.Expected != nil && !req.Expected.matches(m, commit) {
		return result, precondition("package changed; review the installation again")
	}
	if !req.lock(&s.instances) {
		return result, precondition("adapter instance management is in progress")
	}
	defer s.instances.Unlock()
	mutex := s.packageLock(m.ID)
	if !req.lock(mutex) {
		return result, precondition("component management is in progress: " + m.ID)
	}
	defer mutex.Unlock()
	in := component.Install{PluginID: m.ID, Role: m.Role, AdapterID: m.AdapterID, Source: m.Source,
		Version: m.Version, Entrypoint: m.Entrypoint, BuildDigest: staged.Digest}
	if in.Source == component.DevelopmentSource {
		return result, invalid("dev source is reserved for library components")
	}
	previous, err := s.opt.Store.Component.GetInstall(ctx, m.ID)
	if err == nil {
		if !previous.Uninstalled {
			return result, exists("component is already installed: " + m.ID)
		}
		if previous.Source != in.Source || previous.Role != in.Role || previous.AdapterID != in.AdapterID {
			return result, denied("reinstallation source or identity differs from retained binding")
		}
		if !sourcePreview && in.Role == component.RoleWebUI && in.Entrypoint == "" {
			active, err := s.opt.Store.Component.Active(ctx, in.PluginID)
			if err != nil {
				return result, err
			}
			if active != "" {
				return result, precondition("cannot install a static WebUI while a process generation is retained; reinstall the process WebUI or explicitly remove its data with uninstall --purge-data")
			}
		}
	} else if !errors.Is(err, database.ErrNotFound) {
		return result, err
	}

	// 3. 预览替换影响和来源信任要求。确认并通过依赖环检查后才改动已安装组件。
	replaced, confirmation, err := s.planInstallReplacement(ctx, in, req.Replace || req.preview)
	if err != nil {
		return result, err
	}
	if req.preview {
		result, err = s.previewPackage(ctx, m, commit, req.RecommendedVersion)
		result.Affected = confirmation
		return result, err
	}
	result.Affected = confirmation
	if len(confirmation) != 0 && !req.Confirm {
		return result, &ErrNeedsConfirm{Affected: confirmation}
	}
	if err := s.checkCycles(ctx, m, replaced); err != nil {
		return result, err
	}

	// 4. 先卸载被替换组件，再提交新包并沿用已启用的运行意图。
	wasEnabled := false
	for _, id := range replaced {
		oldMutex := s.packageLock(id)
		if !req.lock(oldMutex) {
			return result, precondition("component management is in progress: " + id)
		}
		enabled, readErr := s.opt.Store.Component.Enabled(ctx, id)
		if readErr == nil {
			readErr = s.uninstall(ctx, id, PurgeNone, true)
		}
		oldMutex.Unlock()
		if readErr != nil {
			return result, readErr
		}
		wasEnabled = wasEnabled || enabled
	}
	directory, err := staged.MoveTo(s.opt.Packages)
	if err != nil {
		return result, err
	}
	if err := s.opt.Store.Component.AddInstall(ctx, in); err != nil {
		return result, errors.Join(err, os.RemoveAll(directory))
	}
	if wasEnabled {
		if err := s.enable(ctx, in); err != nil {
			return result, err
		}
	}
	result, err = s.describe(ctx, m.ID, pageRequest{})
	result.Affected = confirmation
	result.Warnings = staged.Warnings
	return result, err
}

// planInstallReplacement 列出安装前需卸载的同类组件，以及确认时要展示的依赖、实例和来源影响。
// allowReplace 为 false 时拒绝替换；开发组件始终拒绝替换。失败时不返回部分计划。
func (s *Service) planInstallReplacement(ctx context.Context, in component.Install, allowReplace bool) (replaced, confirmation []string, err error) {
	installs, err := s.opt.Store.Component.Installs(ctx)
	if err != nil {
		return nil, nil, err
	}
	trusted := trust.MatchesSource(in.PluginID, in.Source)
	for _, old := range installs {
		if old.Source == in.Source {
			trusted = true
		}
		if old.Uninstalled || old.Role != in.Role {
			continue
		}
		if in.Role != component.RoleAgent && in.Role != component.RoleWebUI && (in.Role != component.RoleAdapter || old.AdapterID != in.AdapterID) {
			continue
		}
		if !allowReplace {
			return nil, nil, exists("component of the same kind is already installed: " + old.PluginID)
		}
		if old.Source == component.DevelopmentSource {
			return nil, nil, developmentError(old.PluginID)
		}
		replaced = append(replaced, old.PluginID)
		confirmation = append(confirmation, old.PluginID)
		if old.Role == component.RoleAdapter {
			group := s.opt.Settings.Settings().Adapters[old.AdapterID]
			if group.Package == "" || group.Package == old.PluginID {
				for id := range group.Instances {
					confirmation = append(confirmation, "adapter instance (retained, not migrated): "+id)
				}
			}
		}

		affected, err := s.affected(ctx, old, "")
		if err != nil {
			return nil, nil, err
		}
		confirmation = append(confirmation, affected...)
	}

	if !trusted {
		confirmation = append(confirmation, "trust source: "+in.Source)
	}
	return replaced, confirmation, nil
}

// lock 获取安装和更新所需的管理锁，来自插件调用时仅尝试加锁以免阻塞父调用。
func (req InstallRequest) lock(mutex *sync.Mutex) bool {
	if req.invocation {
		return mutex.TryLock()
	}
	mutex.Lock()
	return true
}

// buildLog 返回源码构建的日志输出，未指定时丢弃输出。
func (req InstallRequest) buildLog() io.Writer {
	if req.log == nil {
		return io.Discard
	}
	return req.log
}

// checkRepository 校验 GitHub 仓库来源的 owner/repo 格式。
func checkRepository(source string) error {
	if !repositoryName.MatchString(source) {
		return invalid("source must be owner/repo")
	}
	for _, part := range strings.Split(source, "/") {
		if part == "." || part == ".." {
			return invalid("source must be owner/repo")
		}
	}
	return nil
}

// exists 构造目标已存在的管理错误。
func exists(message string) error {
	return &validate.Error{Code: pb.ErrorCode_ERROR_CODE_ALREADY_EXISTS, Message: message}
}

// prepare 按安装来源取得程序包并执行预检，成功时交付暂存包。
func (s *Service) prepare(ctx context.Context, req InstallRequest) (_ *packages.Staged, err error) {
	var apiBase, downloadPrefix string
	if req.built == nil {
		apiBase, downloadPrefix, err = s.githubEndpoints(req)
	}
	defer func() {
		if req.Source != "" && err != nil {
			err = downloadFailure{cause: err, prefix: downloadPrefix}
		}
	}()
	if err != nil {
		return nil, err
	}

	// 1. 下载只写临时文件；预检完成前保留已有组件。
	if req.Source != "" && req.Archive != "" {
		return nil, invalid("source and local archive are mutually exclusive")
	}
	if req.Source == "" && req.Archive == "" {
		return nil, invalid("local archive or source is required")
	}
	if req.Ref != "" && !req.Build {
		return nil, invalid("ref requires a source build")
	}
	staging := filepath.Join(filepath.Dir(s.opt.Packages), "staging")
	if err := os.MkdirAll(staging, 0o700); err != nil {
		return nil, err
	}
	input := packages.Input{ID: req.ID, OS: runtime.GOOS, Arch: runtime.GOARCH, ArchivePath: req.Archive}
	var asset release.Download
	if req.built != nil {
		input.ArchivePath, input.Source, input.Version = req.built.archive, "github.com/"+req.Source, req.built.version
	} else if req.Source != "" {
		publication, err := s.githubRelease(ctx, req.Source, apiBase)
		if err != nil {
			return nil, err
		}
		input.Version = strings.TrimPrefix(publication.Tag, "v")
		if req.newerThan != "" {
			if order := compareBundledVersions(input.Version, req.newerThan); order == 0 {
				return nil, errUpToDate
			} else if order < 0 {
				return nil, precondition("latest release " + input.Version + " is older than the installed version " + req.newerThan)
			}
		}
		asset, err = publication.Select(runtime.GOOS, runtime.GOARCH)
		if err != nil {
			return nil, &validate.Error{Code: pb.ErrorCode_ERROR_CODE_UNSUPPORTED, Message: err.Error()}
		}
		if err := asset.Validate(req.Source, publication.Tag); err != nil {
			return nil, denied(err.Error())
		}
		input.ArchivePath, err = s.downloadArchive(ctx, staging, downloadPrefix, asset)
		if err != nil {
			return nil, err
		}
		defer os.Remove(input.ArchivePath)
		input.Source = "github.com/" + req.Source
	}

	// 2. 本地与下载归档共用身份、平台和受控解压检查。
	staged, err := packages.Preflight(input, staging, s.opt.Limits)
	if err != nil {
		return nil, err
	}
	if req.Source != "" && req.built == nil && release.ArchiveName(staged.Manifest) != asset.Name {
		return nil, errors.Join(invalid("archive name does not match the package manifest"), staged.Discard())
	}
	if req.ID != "" && trust.Source(req.ID) != "" && !trust.MatchesSource(req.ID, staged.Manifest.Source) {
		return nil, errors.Join(denied("package source differs from the official component repository"), staged.Discard())
	}
	for _, warning := range staged.Warnings {
		slog.Warn(fmt.Sprintf("Component %s has a package manifest warning: %s", staged.Manifest.ID, warning), "plugin_id", staged.Manifest.ID, "warning", warning)
	}
	return staged, nil
}

// downloadArchive 下载发布归档并校验摘要，失败时清理未完成文件。
func (s *Service) downloadArchive(ctx context.Context, staging, prefix string, asset release.Download) (_ string, err error) {
	// 1. 摘要由已选 API 基址提供；镜像只能提供与该摘要一致的归档。
	expected, err := parseAssetSHA256(asset.Digest, prefix != "")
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
	n, _, err := s.copyGitHubArchive(ctx, prefix, asset.URL, dest, s.opt.Limits.MaxArchiveBytes)
	if err := errors.Join(err, file.Close()); err != nil {
		return "", err
	}
	if expected != nil && !bytes.Equal(expected, digest.Sum(nil)) {
		return "", denied("archive digest does not match the GitHub asset")
	}
	if n != asset.Size {
		return "", invalid("archive size does not match the GitHub asset")
	}
	if expected == nil {
		slog.Warn("GitHub asset has no digest; verified archive size only", "url", asset.URL)
	}
	return file.Name(), nil
}
