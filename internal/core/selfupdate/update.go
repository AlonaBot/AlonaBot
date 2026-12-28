// Package selfupdate 校验并替换 Core 发行程序，在重启交接前维护更新进度。
package selfupdate

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/release"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	components "github.com/AlonaBot/AlonaBot/internal/core/component"
	"github.com/AlonaBot/AlonaBot/internal/core/component/catalog"
	"github.com/AlonaBot/AlonaBot/internal/core/github"
	"github.com/AlonaBot/AlonaBot/internal/core/lifecycle"
	"github.com/AlonaBot/AlonaBot/internal/core/packages"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/shared/adminapi"
)

const (
	// WindowsUnavailable 说明 Windows 自更新入口的限制。
	WindowsUnavailable        = "self-update is disabled on Windows; replace the release archive on the host"
	coreReleaseRepository     = "AlonaBot/AlonaBot"
	coreUpdateBackupSuffix    = ".bak"
	coreUpdatePreflightPeriod = 10 * time.Second
	coreUpdateMaxBinaryBytes  = 256 << 20 // 256 MiB 上限，防止恶意压缩炸弹耗尽磁盘。
)

var releaseAdminAPIMajorPattern = regexp.MustCompile(`(?im)\badmin_api_major\s*[:=]\s*([1-9]\d*)\b`)

// Updater 独占生命周期操作权，后台更新结束前由宿主等待资源归还。
type Updater struct {
	Catalog *catalog.Reader
	Gate    *lifecycle.Gate
	GitHub  *github.Client
	Limits  packages.Limits
	Running *sync.WaitGroup
	Restart func() error
}

// Start 校验目标版本并登记更新，返回时后台任务已由宿主接管。
func (s *Updater) Start(rawCurrentVersion, targetVersion, executablePath string) (adminapi.CoreUpdateStatus, error) {
	// 1. 允许省略目标版本，明确指定时要求高于当前版本。
	currentVersion := strings.TrimPrefix(strings.TrimSpace(rawCurrentVersion), "v")
	requestedVersion := strings.TrimPrefix(strings.TrimSpace(targetVersion), "v")
	if requestedVersion != "" {
		if !manifest.ValidVersion(requestedVersion) {
			return adminapi.CoreUpdateStatus{}, problem.Invalid("target_version must be a valid SemVer version")
		}
		if manifest.ValidVersion(currentVersion) && components.CompareBundledVersions(requestedVersion, currentVersion) <= 0 {
			return adminapi.CoreUpdateStatus{}, problem.Invalid(fmt.Sprintf("target_version %s must be newer than current version %s", requestedVersion, currentVersion))
		}
	}

	// 2. 独占生命周期操作并发布升级初始状态。
	if err := s.Gate.TryAcquireLifecycle("update"); err != nil {
		return adminapi.CoreUpdateStatus{}, err
	}
	initial := adminapi.CoreUpdateStatus{
		State:          adminapi.CoreUpdateChecking,
		CurrentVersion: currentVersion,
		TargetVersion:  requestedVersion,
		StartedAt:      time.Now().UTC().Format(time.RFC3339),
	}
	s.Gate.SetUpdateStatus(initial)

	// 在响应可能阻塞前登记资源所有权，停机先排空更新；重启只向主循环投递信号。
	s.Running.Go(func() { s.runCoreUpdate(initial, executablePath) })
	return initial, nil
}

// runCoreUpdate 下载并校验 Core 发布包，准备替换后交给重启流程，失败时保留升级状态。
func (s *Updater) runCoreUpdate(status adminapi.CoreUpdateStatus, executablePath string) {
	ctx, cancel := s.GitHub.CoreBackgroundContext()
	defer cancel()

	restarting := false
	defer func() {
		if !restarting {
			s.Gate.Release("update")
		}
	}()

	fail := func(err error, prefix string) {
		if prefix != "" {
			err = github.DownloadError{Cause: err, Prefix: prefix}
		} else {
			err = github.DownloadError{Cause: err}
		}
		status.State = adminapi.CoreUpdateFailed
		status.Error = err.Error()
		s.Gate.SetUpdateStatus(status)
		slog.Error(fmt.Sprintf("Core self-update failed: %v", err), "target_version", status.TargetVersion, "error", err)
	}

	// 1. 拉取发行元数据并核对平台归档资产及 SHA256 信任根。
	apiBase, downloadPrefix, err := s.GitHub.Endpoints(adminapi.InstallRequest{})
	if err != nil {
		fail(err, "")
		return
	}
	publication, err := s.fetchCoreRelease(ctx, apiBase, status.TargetVersion)
	if err != nil {
		fail(err, "")
		return
	}
	targetVersion := strings.TrimPrefix(publication.Tag, "v")
	if manifest.ValidVersion(status.CurrentVersion) && components.CompareBundledVersions(targetVersion, status.CurrentVersion) <= 0 {
		fail(problem.Invalid(fmt.Sprintf("target_version %s must be newer than current version %s", targetVersion, status.CurrentVersion)), "")
		return
	}
	status.TargetVersion = targetVersion
	warning, err := s.checkReleaseWebUICompatibility(ctx, publication.Body)
	if err != nil {
		fail(err, "")
		return
	}
	status.AdminAPIMajorWarning = warning

	assetName := coreArchiveAssetName(targetVersion, runtime.GOOS, runtime.GOARCH)
	asset, err := selectCoreArchiveAsset(publication.Assets, assetName)
	if err != nil {
		fail(err, "")
		return
	}
	if err := asset.Validate(coreReleaseRepository, publication.Tag); err != nil {
		fail(problem.Denied(err.Error()), "")
		return
	}
	expectedDigest, err := github.ParseAssetSHA256(asset.Digest, downloadPrefix != "")
	if err != nil {
		fail(err, "")
		return
	}
	status.TotalBytes = asset.Size
	status.State = adminapi.CoreUpdateDownloading
	s.Gate.SetUpdateStatus(status)

	// 2. 流式下载归档至可执行文件同目录临时文件，并校验大小与 SHA256 摘要。
	targetDir := filepath.Dir(executablePath)
	archivePath, downloadedBytes, err := s.downloadCoreArchive(ctx, targetDir, downloadPrefix, asset, expectedDigest)
	if err != nil {
		fail(err, downloadPrefix)
		return
	}
	defer func() {
		if removeErr := os.Remove(archivePath); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
			slog.Warn(fmt.Sprintf("Failed to remove temporary Core update archive: %v", removeErr), "path", archivePath, "error", removeErr)
		}
	}()
	status.DownloadedBytes = downloadedBytes
	if status.TotalBytes == 0 {
		status.TotalBytes = downloadedBytes
	}
	status.State = adminapi.CoreUpdateVerifying
	s.Gate.SetUpdateStatus(status)

	// 3. 安全解压二进制并在空临时工作目录运行 --version 预检。
	entryPath := coreArchiveBinaryPath(targetVersion, runtime.GOOS, runtime.GOARCH)
	stagedBinary, err := extractCoreBinary(archivePath, targetDir, entryPath, runtime.GOOS)
	if err != nil {
		fail(err, "")
		return
	}
	stagedRemoved := false
	defer func() {
		if !stagedRemoved {
			if removeErr := os.Remove(stagedBinary); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
				slog.Warn(fmt.Sprintf("Failed to remove temporary Core update binary: %v", removeErr), "path", stagedBinary, "error", removeErr)
			}
		}
	}()
	if err := verifyCoreBinaryVersion(ctx, stagedBinary, targetVersion); err != nil {
		fail(err, "")
		return
	}

	// 4. 备份旧二进制为 <executablePath>.bak 并原子替换目标二进制。
	if err := ctx.Err(); err != nil {
		fail(err, "")
		return
	}
	status.State = adminapi.CoreUpdateApplying
	s.Gate.SetUpdateStatus(status)
	if err := replaceCoreExecutable(executablePath, stagedBinary); err != nil {
		fail(err, "")
		return
	}
	stagedRemoved = true

	// 5. 通过独立生命周期通道通知主循环优雅停机并重启至新二进制。
	status.State = adminapi.CoreUpdateRestarting
	s.Gate.SetUpdateStatus(status)
	restarting = true
	if err := s.Restart(); err != nil {
		restarting = false
		fail(fmt.Errorf("trigger restart after applying update: %w", err), "")
		return
	}
}

// fetchCoreRelease 从配置的 GitHub API 读取指定版本或最新的 Core 发布记录。
func (s *Updater) fetchCoreRelease(ctx context.Context, apiBase, targetVersion string) (github.Publication, error) {
	var publication github.Publication
	address := strings.TrimRight(apiBase, "/") + "/repos/" + coreReleaseRepository + "/releases/latest"
	if targetVersion != "" {
		address = strings.TrimRight(apiBase, "/") + "/repos/" + coreReleaseRepository + "/releases/tags/v" + targetVersion
	}
	raw, statusCode, err := s.GitHub.ReadAPI(ctx, address, "application/vnd.github+json")
	if err != nil {
		if statusCode == http.StatusNotFound {
			return publication, errors.Join(&validate.Error{Code: pb.ErrorCode_ERROR_CODE_NOT_FOUND, Message: "Core release not found"}, err)
		}
		return publication, err
	}
	if err := json.Unmarshal(raw, &publication); err != nil {
		var field *json.UnmarshalTypeError
		if errors.As(err, &field) && field.Field == "assets.digest" {
			return publication, problem.Denied("invalid GitHub asset digest")
		}
		return publication, fmt.Errorf("parse Core release: %w", err)
	}
	if err := publication.Validate(coreReleaseRepository); err != nil {
		return publication, problem.Invalid(err.Error())
	}
	return publication, nil
}

// checkReleaseWebUICompatibility 比对发布声明与已启用 WebUI 的 Admin API 版本，返回兼容性提示。
func (s *Updater) checkReleaseWebUICompatibility(ctx context.Context, releaseBody string) (string, error) {
	declaredMajor, ok := parseReleaseAdminAPIMajor(releaseBody)
	if !ok {
		return "", nil
	}
	webUIMaxMajor, found, err := s.enabledWebUIAdminAPIMaxMajor(ctx)
	if err != nil {
		return "", fmt.Errorf("check enabled WebUI compatibility: %w", err)
	}
	if !found || declaredMajor <= webUIMaxMajor {
		return "", nil
	}
	return fmt.Sprintf("target Core declares admin_api_major %d, which exceeds the enabled WebUI admin_api_max_major %d; update the WebUI after upgrading Core", declaredMajor, webUIMaxMajor), nil
}

// parseReleaseAdminAPIMajor 从发行说明识别有效的 Admin API 主版本声明。
func parseReleaseAdminAPIMajor(body string) (uint32, bool) {
	matches := releaseAdminAPIMajorPattern.FindStringSubmatch(body)
	if len(matches) != 2 {
		return 0, false
	}
	parsed, err := strconv.ParseUint(matches[1], 10, 32)
	if err != nil || parsed == 0 {
		return 0, false
	}
	return uint32(parsed), true
}

// enabledWebUIAdminAPIMaxMajor 返回首个已启用且声明了 Admin API 主版本上限的 WebUI 所声明的上限。
func (s *Updater) enabledWebUIAdminAPIMaxMajor(ctx context.Context) (uint32, bool, error) {
	if s.Catalog == nil {
		return 0, false, nil
	}
	installs, err := s.Catalog.Records.Installs(ctx)
	if err != nil {
		return 0, false, fmt.Errorf("list installed components: %w", err)
	}

	for _, install := range installs {
		if install.Role != component.RoleWebUI || install.Uninstalled {
			continue
		}
		enabled, err := s.Catalog.Records.Enabled(ctx, install.PluginID)
		if err != nil {
			return 0, false, fmt.Errorf("read enabled state for WebUI %s: %w", install.PluginID, err)
		}
		if !enabled {
			continue
		}

		parsed, err := s.Catalog.Manifest(ctx, install.PluginID)
		if err != nil {
			return 0, false, fmt.Errorf("read manifest for WebUI %s: %w", install.PluginID, err)
		}
		if parsed.AdminAPIMaxMajor == 0 {
			continue
		}
		return parsed.AdminAPIMaxMajor, true, nil
	}

	return 0, false, nil
}

// coreArchiveAssetName 返回给定版本、系统和架构的整合归档文件名。
func coreArchiveAssetName(version, goos, goarch string) string {
	extension := ".tar.gz"
	if goos == "windows" {
		extension = ".zip"
	}
	return fmt.Sprintf("alonabot-%s-%s-%s%s", version, goos, goarch, extension)
}

// coreArchiveBinaryPath 返回指定整合归档内的 Core 二进制路径。
func coreArchiveBinaryPath(version, goos, goarch string) string {
	binaryName := "alonabot"
	if goos == "windows" {
		binaryName = "alonabot.exe"
	}
	return fmt.Sprintf("alonabot-%s-%s-%s/%s", version, goos, goarch, binaryName)
}

// selectCoreArchiveAsset 按精确名称从发布资产中选中 Core 归档。
func selectCoreArchiveAsset(assets []release.Download, expectedName string) (release.Download, error) {
	for _, asset := range assets {
		if asset.Name == expectedName {
			return asset, nil
		}
	}
	return release.Download{}, &validate.Error{
		Code:    pb.ErrorCode_ERROR_CODE_UNSUPPORTED,
		Message: fmt.Sprintf("Core release does not contain archive %s", expectedName),
	}
}

type progressWriter struct {
	written  int64
	onUpdate func(int64)
}

// Write 按已写入归档的字节数发布进度，不持有文件句柄。
func (p *progressWriter) Write(chunk []byte) (int, error) {
	p.written += int64(len(chunk))
	if p.onUpdate != nil {
		p.onUpdate(p.written)
	}
	return len(chunk), nil
}

// downloadCoreArchive 下载 Core 归档到临时文件，核对发布摘要并返回路径与大小。
func (s *Updater) downloadCoreArchive(ctx context.Context, targetDir, downloadPrefix string, asset release.Download, expectedDigest []byte) (_ string, _ int64, err error) {
	// 1. 按发行资产后缀创建临时归档，下载或验收失败时清理该路径。
	pattern := ".alonabot-update-archive-*.tar.gz"
	if strings.HasSuffix(asset.Name, ".zip") {
		pattern = ".alonabot-update-archive-*.zip"
	}
	file, err := os.CreateTemp(targetDir, pattern)
	if err != nil {
		return "", 0, fmt.Errorf("create temporary Core archive: %w", err)
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.Remove(file.Name()))
		}
	}()

	// 2. 写入归档并报告下载进度；有预期摘要时同时累积校验值，关闭文件后才验收。
	hasher := sha256.New()
	tracker := &progressWriter{onUpdate: s.Gate.UpdateProgress}
	writers := []io.Writer{file, tracker}
	if expectedDigest != nil {
		writers = append(writers, hasher)
	}
	written, _, copyErr := s.GitHub.CopyArchive(ctx, downloadPrefix, asset.URL, io.MultiWriter(writers...), max(s.Limits.MaxArchiveBytes, int64(coreUpdateMaxBinaryBytes)))
	if err = errors.Join(copyErr, file.Close()); err != nil {
		return "", written, err
	}

	// 3. 有预期摘要或正数大小时分别核对。通过后交付临时路径和已写字节数。
	if expectedDigest != nil && !bytes.Equal(expectedDigest, hasher.Sum(nil)) {
		return "", written, problem.Denied("Core archive digest does not match the GitHub asset")
	}
	if asset.Size > 0 && written != asset.Size {
		return "", written, problem.Invalid("Core archive size does not match the GitHub asset")
	}
	if expectedDigest == nil {
		slog.Warn("Core release asset has no digest; verified archive size only", "url", asset.URL)
	}
	return file.Name(), written, nil
}

// validateArchiveEntryPath 归一归档条目路径，并拒绝绝对路径、越界路径和无效字符。
func validateArchiveEntryPath(rawName string) (string, error) {
	normalized := strings.ReplaceAll(rawName, "\\", "/")
	if strings.HasPrefix(normalized, "/") || strings.Contains(normalized, "\x00") {
		return "", problem.Invalid("Core archive contains an absolute or invalid entry path: " + rawName)
	}
	cleaned := path.Clean(strings.TrimSuffix(normalized, "/"))
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", problem.Invalid("Core archive entry escapes root directory: " + rawName)
	}
	return cleaned, nil
}

// extractCoreBinary 按归档格式选择提取方式，返回暂存的 Core 二进制路径。
func extractCoreBinary(archivePath, targetDir, expectedEntry, goos string) (string, error) {
	if strings.HasSuffix(archivePath, ".zip") {
		return extractCoreBinaryFromZip(archivePath, targetDir, expectedEntry)
	}
	return extractCoreBinaryFromTarGz(archivePath, targetDir, expectedEntry, goos)
}

// extractCoreBinaryFromTarGz 校验 tar.gz 内的条目并暂存指定二进制，失败时清理暂存文件。
func extractCoreBinaryFromTarGz(archivePath, targetDir, expectedEntry, goos string) (_ string, err error) {
	var stagedPath string
	// 先注册临时二进制清理，保证后续条目校验失败或关闭归档失败时一并清理并保留清理错误。
	defer func() {
		if err != nil && stagedPath != "" {
			if removeErr := os.Remove(stagedPath); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
				err = errors.Join(err, removeErr)
			}
		}
	}()

	input, err := os.Open(archivePath)
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, input.Close()) }()
	gzipReader, err := gzip.NewReader(input)
	if err != nil {
		return "", problem.Invalid("Core archive is not valid gzip: " + err.Error())
	}
	defer func() { err = errors.Join(err, gzipReader.Close()) }()

	tarReader := tar.NewReader(gzipReader)
	found := false
	for {
		header, nextErr := tarReader.Next()
		if errors.Is(nextErr, io.EOF) {
			break
		}
		if nextErr != nil {
			return "", problem.Invalid("Core archive is not valid tar: " + nextErr.Error())
		}
		cleaned, pathErr := validateArchiveEntryPath(header.Name)
		if pathErr != nil {
			return "", pathErr
		}
		switch header.Typeflag {
		case tar.TypeDir:
			continue
		case tar.TypeReg:
		default:
			return "", problem.Invalid(fmt.Sprintf("Core archive contains unsupported entry type %q: %s", header.Typeflag, header.Name))
		}
		if cleaned != expectedEntry {
			continue
		}
		if found {
			return "", problem.Invalid("Core archive contains duplicate executable entries")
		}
		found = true
		stagedPath, err = writeStagedCoreBinary(targetDir, tarReader, goos)
		if err != nil {
			return "", err
		}
	}
	if !found {
		return "", problem.Invalid("Core archive does not contain " + expectedEntry)
	}
	return stagedPath, nil
}

// extractCoreBinaryFromZip 校验 zip 内的条目并暂存指定二进制，失败时清理暂存文件。
func extractCoreBinaryFromZip(archivePath, targetDir, expectedEntry string) (_ string, err error) {
	var stagedPath string
	defer func() {
		if err != nil && stagedPath != "" {
			if removeErr := os.Remove(stagedPath); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
				err = errors.Join(err, removeErr)
			}
		}
	}()

	reader, err := zip.OpenReader(archivePath)
	if err != nil {
		return "", problem.Invalid("Core archive is not valid zip: " + err.Error())
	}
	defer func() { err = errors.Join(err, reader.Close()) }()

	found := false
	for _, entry := range reader.File {
		cleaned, pathErr := validateArchiveEntryPath(entry.Name)
		if pathErr != nil {
			return "", pathErr
		}
		mode := entry.Mode()
		if mode&os.ModeSymlink != 0 {
			return "", problem.Invalid("Core archive must not contain symbolic links: " + entry.Name)
		}
		if entry.FileInfo().IsDir() {
			continue
		}
		if !mode.IsRegular() && mode.Type() != 0 {
			return "", problem.Invalid("Core archive contains a non-regular file: " + entry.Name)
		}
		if cleaned != expectedEntry {
			continue
		}
		if found {
			return "", problem.Invalid("Core archive contains duplicate executable entries")
		}
		found = true
		content, openErr := entry.Open()
		if openErr != nil {
			return "", openErr
		}
		writtenPath, writeErr := writeStagedCoreBinary(targetDir, content, "windows")
		stagedPath = writtenPath
		if err = errors.Join(writeErr, content.Close()); err != nil {
			return "", err
		}
	}
	if !found {
		return "", problem.Invalid("Core archive does not contain " + expectedEntry)
	}
	return stagedPath, nil
}

// writeStagedCoreBinary 在目标目录写出临时 Core 可执行文件，成功关闭后返回路径。
func writeStagedCoreBinary(targetDir string, source io.Reader, goos string) (_ string, err error) {
	// 1. 创建目标目录中的临时文件，失败时清理该路径。
	pattern := ".alonabot-update-bin-*"
	if goos == "windows" {
		pattern += ".exe"
	}
	file, err := os.CreateTemp(targetDir, pattern)
	if err != nil {
		return "", fmt.Errorf("create staged Core executable: %w", err)
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.Remove(file.Name()))
		}
	}()

	// 2. 写入二进制，多读取一字节以识别超限。通过检查后设置执行权限（Windows 除外），关闭成功后交给调用方。
	written, copyErr := io.Copy(file, io.LimitReader(source, coreUpdateMaxBinaryBytes+1))
	if copyErr != nil {
		return "", errors.Join(copyErr, file.Close())
	}
	if written > coreUpdateMaxBinaryBytes {
		return "", errors.Join(&validate.Error{Code: pb.ErrorCode_ERROR_CODE_RESOURCE_EXHAUSTED, Message: "extracted Core binary exceeds the size limit"}, file.Close())
	}

	if goos != "windows" {
		if chmodErr := file.Chmod(0o755); chmodErr != nil {
			return "", errors.Join(chmodErr, file.Close())
		}
	}
	if closeErr := file.Close(); closeErr != nil {
		return "", closeErr
	}
	return file.Name(), nil
}

// verifyCoreBinaryVersion 在独立空临时工作目录内执行 <new-bin> --version，核对首行版本号。
func verifyCoreBinaryVersion(ctx context.Context, binaryPath, targetVersion string) error {
	emptyDir, err := os.MkdirTemp("", "alonabot-preflight-*")
	if err != nil {
		return fmt.Errorf("create preflight directory: %w", err)
	}
	defer func() {
		if removeErr := os.RemoveAll(emptyDir); removeErr != nil {
			slog.Warn(fmt.Sprintf("Failed to clean up Core preflight directory: %v", removeErr), "path", emptyDir, "error", removeErr)
		}
	}()
	preflightCtx, cancel := context.WithTimeout(ctx, coreUpdatePreflightPeriod)
	defer cancel()
	command := exec.CommandContext(preflightCtx, binaryPath, "--version")
	command.Dir = emptyDir
	output, err := command.CombinedOutput()
	if err != nil {
		return fmt.Errorf("preflight --version failed: %w: %s", err, strings.TrimSpace(string(output)))
	}
	firstLine, _, _ := strings.Cut(strings.TrimSpace(string(output)), "\n")
	firstLine = strings.TrimSpace(firstLine)
	expected := "alonabot version " + targetVersion
	if firstLine != expected && !strings.HasPrefix(firstLine, expected+" ") {
		return problem.Invalid(fmt.Sprintf("preflight --version mismatch: got %q, want prefix %q", firstLine, expected))
	}
	return nil
}
