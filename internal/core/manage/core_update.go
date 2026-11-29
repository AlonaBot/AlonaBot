package manage

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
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
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/release"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
)

const (
	windowsSelfUpdateUnavailable = "self-update is disabled on Windows; replace the release archive on the host"
	coreReleaseRepository        = "AlonaBot/AlonaBot"
	coreUpdateBackupSuffix       = ".bak"
	coreUpdatePreflightPeriod    = 10 * time.Second
	coreUpdateMaxBinaryBytes     = 256 << 20 // 256 MiB 上限，防止恶意压缩炸弹耗尽磁盘。
)

var releaseAdminAPIMajorPattern = regexp.MustCompile(`(?im)\badmin_api_major\s*[:=]\s*([1-9]\d*)\b`)

func (s *Service) handleCoreUpdateStatus(w http.ResponseWriter, _ *http.Request) {
	currentVersion := ""
	if s.opt.CoreInfo != nil {
		currentVersion, _, _ = s.opt.CoreInfo()
	}
	w.Header().Set("Cache-Control", "no-store")
	respond(w, s.lifecycle.snapshot(strings.TrimPrefix(currentVersion, "v")), nil)
}

func (s *Service) handleCoreUpdateApply(w http.ResponseWriter, r *http.Request) {
	var request struct {
		TargetVersion string `json:"target_version"`
	}
	if err := decodeOptional(r, &request); err != nil {
		respond(w, nil, err)
		return
	}
	capabilities := s.coreLifecycleCapabilities()
	if !capabilities.CanSelfUpdate {
		reason := capabilities.UnavailableReason
		if reason == "" {
			reason = "Core self-update is unavailable in this environment"
		}
		respond(w, nil, precondition(reason))
		return
	}
	rawCurrentVersion := ""
	if s.opt.CoreInfo != nil {
		rawCurrentVersion, _, _ = s.opt.CoreInfo()
	}
	currentVersion := strings.TrimPrefix(strings.TrimSpace(rawCurrentVersion), "v")
	requestedVersion := strings.TrimPrefix(strings.TrimSpace(request.TargetVersion), "v")
	if requestedVersion != "" {
		if !manifest.ValidVersion(requestedVersion) {
			respond(w, nil, invalid("target_version must be a valid SemVer version"))
			return
		}
		if manifest.ValidVersion(currentVersion) && compareBundledVersions(requestedVersion, currentVersion) <= 0 {
			respond(w, nil, invalid(fmt.Sprintf("target_version %s must be newer than current version %s", requestedVersion, currentVersion)))
			return
		}
	}
	if err := s.acquireCoreLifecycle("update"); err != nil {
		respond(w, nil, err)
		return
	}
	initial := CoreUpdateStatus{
		State:          CoreUpdateChecking,
		CurrentVersion: currentVersion,
		TargetVersion:  requestedVersion,
		StartedAt:      time.Now().UTC().Format(time.RFC3339),
	}
	s.lifecycle.setUpdateStatus(initial)
	respondAccepted(w, initial)

	// 自更新在独立于 s.running 的协程执行，避免 Core.shutdown 等待 s.Wait 时发生死锁。
	go s.runCoreUpdate(initial, capabilities.ExecutablePath)
}

func (s *Service) runCoreUpdate(status CoreUpdateStatus, executablePath string) {
	ctx, cancel := s.coreUpdateContext()
	defer cancel()

	restarting := false
	defer func() {
		if !restarting {
			s.lifecycle.release("update")
		}
	}()

	fail := func(err error, prefix string) {
		if prefix != "" {
			err = downloadFailure{cause: err, prefix: prefix}
		} else {
			err = downloadFailure{cause: err}
		}
		status.State = CoreUpdateFailed
		status.Error = err.Error()
		s.lifecycle.setUpdateStatus(status)
		slog.Error(fmt.Sprintf("Core self-update failed: %v", err), "target_version", status.TargetVersion, "error", err)
	}

	// 1. 拉取发行元数据并核对平台归档资产及 SHA256 信任根。
	apiBase, downloadPrefix, err := s.githubEndpoints(InstallRequest{})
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
	if manifest.ValidVersion(status.CurrentVersion) && compareBundledVersions(targetVersion, status.CurrentVersion) <= 0 {
		fail(invalid(fmt.Sprintf("target_version %s must be newer than current version %s", targetVersion, status.CurrentVersion)), "")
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
		fail(denied(err.Error()), "")
		return
	}
	expectedDigest, err := parseAssetSHA256(asset.Digest, downloadPrefix != "")
	if err != nil {
		fail(err, "")
		return
	}
	status.TotalBytes = asset.Size
	status.State = CoreUpdateDownloading
	s.lifecycle.setUpdateStatus(status)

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
	status.State = CoreUpdateVerifying
	s.lifecycle.setUpdateStatus(status)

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
	status.State = CoreUpdateApplying
	s.lifecycle.setUpdateStatus(status)
	if err := replaceCoreExecutable(executablePath, stagedBinary); err != nil {
		fail(err, "")
		return
	}
	stagedRemoved = true

	// 5. 通过独立生命周期通道通知主循环优雅停机并重启至新二进制。
	status.State = CoreUpdateRestarting
	s.lifecycle.setUpdateStatus(status)
	restarting = true
	if err := s.opt.CoreLifecycle.RequestRestart(); err != nil {
		restarting = false
		fail(fmt.Errorf("trigger restart after applying update: %w", err), "")
		return
	}
}

func (s *Service) fetchCoreRelease(ctx context.Context, apiBase, targetVersion string) (githubPublication, error) {
	var publication githubPublication
	address := strings.TrimRight(apiBase, "/") + "/repos/" + coreReleaseRepository + "/releases/latest"
	if targetVersion != "" {
		address = strings.TrimRight(apiBase, "/") + "/repos/" + coreReleaseRepository + "/releases/tags/v" + targetVersion
	}
	raw, statusCode, err := s.readGitHubAPI(ctx, address, "application/vnd.github+json")
	if err != nil {
		if statusCode == http.StatusNotFound {
			return publication, errors.Join(&validate.Error{Code: pb.ErrorCode_ERROR_CODE_NOT_FOUND, Message: "Core release not found"}, err)
		}
		return publication, err
	}
	if err := json.Unmarshal(raw, &publication); err != nil {
		var field *json.UnmarshalTypeError
		if errors.As(err, &field) && field.Field == "assets.digest" {
			return publication, denied("invalid GitHub asset digest")
		}
		return publication, fmt.Errorf("parse Core release: %w", err)
	}
	if err := publication.Validate(coreReleaseRepository); err != nil {
		return publication, invalid(err.Error())
	}
	return publication, nil
}

func (s *Service) checkReleaseWebUICompatibility(ctx context.Context, releaseBody string) (string, error) {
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

func (s *Service) enabledWebUIAdminAPIMaxMajor(ctx context.Context) (uint32, bool, error) {
	if s.opt.Store == nil {
		return 0, false, nil
	}
	installs, err := s.opt.Store.Installs(ctx)
	if err != nil {
		return 0, false, fmt.Errorf("list installed components: %w", err)
	}
	for _, install := range installs {
		if install.Role != state.RoleWebUI || install.Uninstalled {
			continue
		}
		enabled, err := s.opt.Store.Enabled(ctx, install.PluginID)
		if err != nil {
			return 0, false, fmt.Errorf("read enabled state for WebUI %s: %w", install.PluginID, err)
		}
		if !enabled {
			continue
		}
		parsed, err := s.manifest(ctx, install.PluginID)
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

func coreArchiveAssetName(version, goos, goarch string) string {
	extension := ".tar.gz"
	if goos == "windows" {
		extension = ".zip"
	}
	return fmt.Sprintf("alonabot-%s-%s-%s%s", version, goos, goarch, extension)
}

func coreArchiveBinaryPath(version, goos, goarch string) string {
	binaryName := "alonabot"
	if goos == "windows" {
		binaryName = "alonabot.exe"
	}
	return fmt.Sprintf("alonabot-%s-%s-%s/%s", version, goos, goarch, binaryName)
}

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

func parseAssetSHA256(rawDigest string, requireDigest bool) ([]byte, error) {
	if rawDigest == "" {
		if requireDigest {
			return nil, denied("GitHub asset has no digest; clear the download prefix and try again")
		}
		return nil, nil
	}
	algorithm, hexDigest, _ := strings.Cut(rawDigest, ":")
	if algorithm != "sha256" {
		return nil, denied("unsupported GitHub asset digest algorithm")
	}
	expected, err := hex.DecodeString(hexDigest)
	if err != nil || len(expected) != sha256.Size {
		return nil, denied("invalid GitHub asset digest")
	}
	return expected, nil
}

type progressWriter struct {
	written  int64
	onUpdate func(int64)
}

func (p *progressWriter) Write(chunk []byte) (int, error) {
	p.written += int64(len(chunk))
	if p.onUpdate != nil {
		p.onUpdate(p.written)
	}
	return len(chunk), nil
}

func (s *Service) downloadCoreArchive(ctx context.Context, targetDir, downloadPrefix string, asset release.Download, expectedDigest []byte) (_ string, _ int64, err error) {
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
	hasher := sha256.New()
	tracker := &progressWriter{onUpdate: s.lifecycle.updateProgress}
	writers := []io.Writer{file, tracker}
	if expectedDigest != nil {
		writers = append(writers, hasher)
	}
	written, copyErr := s.copyCoreArchive(ctx, downloadPrefix, asset.URL, io.MultiWriter(writers...))
	if err = errors.Join(copyErr, file.Close()); err != nil {
		return "", written, err
	}
	if expectedDigest != nil && !bytes.Equal(expectedDigest, hasher.Sum(nil)) {
		return "", written, denied("Core archive digest does not match the GitHub asset")
	}
	if asset.Size > 0 && written != asset.Size {
		return "", written, invalid("Core archive size does not match the GitHub asset")
	}
	if expectedDigest == nil {
		slog.Warn("Core release asset has no digest; verified archive size only", "url", asset.URL)
	}
	return file.Name(), written, nil
}

func (s *Service) copyCoreArchive(ctx context.Context, prefix, originalURL string, dest io.Writer) (int64, error) {
	ctx, cancel := context.WithTimeout(ctx, s.opt.Tuning.InstallDownloadTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, prefix+originalURL, nil)
	if err != nil {
		return 0, err
	}
	response, err := s.opt.HTTPClient.Do(request)
	if err != nil {
		return 0, err
	}
	if response.StatusCode != http.StatusOK {
		return 0, s.githubHTTPError(request.URL.String(), response)
	}
	limit := max(s.opt.Limits.MaxArchiveBytes, int64(coreUpdateMaxBinaryBytes))
	n, copyErr := io.Copy(dest, io.LimitReader(response.Body, limit+1))
	if err := errors.Join(copyErr, response.Body.Close()); err != nil {
		return n, err
	}
	if n > limit {
		return n, &validate.Error{Code: pb.ErrorCode_ERROR_CODE_RESOURCE_EXHAUSTED, Message: "Core archive exceeds the size limit"}
	}
	return n, nil
}

func validateArchiveEntryPath(rawName string) (string, error) {
	normalized := strings.ReplaceAll(rawName, "\\", "/")
	if strings.HasPrefix(normalized, "/") || strings.Contains(normalized, "\x00") {
		return "", invalid("Core archive contains an absolute or invalid entry path: " + rawName)
	}
	cleaned := path.Clean(strings.TrimSuffix(normalized, "/"))
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", invalid("Core archive entry escapes root directory: " + rawName)
	}
	return cleaned, nil
}

func extractCoreBinary(archivePath, targetDir, expectedEntry, goos string) (string, error) {
	if strings.HasSuffix(archivePath, ".zip") {
		return extractCoreBinaryFromZip(archivePath, targetDir, expectedEntry)
	}
	return extractCoreBinaryFromTarGz(archivePath, targetDir, expectedEntry, goos)
}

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
		return "", invalid("Core archive is not valid gzip: " + err.Error())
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
			return "", invalid("Core archive is not valid tar: " + nextErr.Error())
		}
		cleaned, pathErr := validateArchiveEntryPath(header.Name)
		if pathErr != nil {
			return "", pathErr
		}
		switch header.Typeflag {
		case tar.TypeDir:
			continue
		case tar.TypeReg, tar.TypeRegA:
		default:
			return "", invalid(fmt.Sprintf("Core archive contains unsupported entry type %q: %s", header.Typeflag, header.Name))
		}
		if cleaned != expectedEntry {
			continue
		}
		if found {
			return "", invalid("Core archive contains duplicate executable entries")
		}
		found = true
		stagedPath, err = writeStagedCoreBinary(targetDir, tarReader, goos)
		if err != nil {
			return "", err
		}
	}
	if !found {
		return "", invalid("Core archive does not contain " + expectedEntry)
	}
	return stagedPath, nil
}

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
		return "", invalid("Core archive is not valid zip: " + err.Error())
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
			return "", invalid("Core archive must not contain symbolic links: " + entry.Name)
		}
		if entry.FileInfo().IsDir() {
			continue
		}
		if !mode.IsRegular() && mode.Type() != 0 {
			return "", invalid("Core archive contains a non-regular file: " + entry.Name)
		}
		if cleaned != expectedEntry {
			continue
		}
		if found {
			return "", invalid("Core archive contains duplicate executable entries")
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
		return "", invalid("Core archive does not contain " + expectedEntry)
	}
	return stagedPath, nil
}

func writeStagedCoreBinary(targetDir string, source io.Reader, goos string) (_ string, err error) {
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
		return invalid(fmt.Sprintf("preflight --version mismatch: got %q, want prefix %q", firstLine, expected))
	}
	return nil
}
