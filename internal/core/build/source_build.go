package build

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	"github.com/AlonaBot/AlonaBot/internal/core/build/generate"
	"github.com/AlonaBot/AlonaBot/internal/core/build/pluginkit"
	"github.com/AlonaBot/AlonaBot/internal/core/github"
	"github.com/AlonaBot/AlonaBot/internal/core/packages"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"go.yaml.in/yaml/v3"
)

// shortCommitLength 是非标签构建写入版本 build metadata 的提交前缀长度，与 Go 伪版本一致。
const shortCommitLength = 12

var (
	commitName = regexp.MustCompile(`^[0-9a-f]{40}$`)
	// refName 只允许分支、标签与提交常用的字符，这些字符在地址中无需转义；拼进下载地址前在此拒绝其余输入。
	refName = regexp.MustCompile(`^[A-Za-z0-9._/-]{1,255}$`)
)

// Artifact 是一次源码构建产出的组件归档；dir 是 data_dir/staging 下的独占目录。
type Artifact struct {
	Commit                string
	Project               *manifest.Manifest
	dir, Archive, Version string
}

// Remove 删除源码构建输出所在的暂存目录。
func (b *Artifact) Remove() error { return os.RemoveAll(b.dir) }

// Build 下载 GitHub 源码 tarball，并用按需下载的 Go 工具链为本机平台打包。
// 直接以 SemVer 标签名指定 Ref 时，版本取标签，并由预检核对 plugin.yaml；其他提交的版本为 plugin.yaml 的版本加
// 「+<12 位提交>」的 build metadata。构建之间串行执行。
func (s *Builder) Build(ctx context.Context, req packages.InstallRequest, preview bool, log io.Writer) (_ *Artifact, err error) {
	// 1. 校验请求，取得下载前缀，并等待其他构建结束。
	if req.Archive != "" || req.Source == "" {
		return nil, problem.Invalid("source builds require source and no local archive")
	}
	if err := github.CheckRepository(req.Source); err != nil {
		return nil, err
	}
	ref := req.Ref
	if ref == "" {
		ref = "HEAD"
	}
	if !refName.MatchString(ref) || strings.Contains(ref, "..") {
		return nil, problem.Invalid("invalid ref")
	}
	_, prefix, err := s.GitHub.Endpoints(req.GitHubAPIBase, req.GitHubDownloadPrefix)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			err = github.DownloadError{Cause: err, Prefix: prefix}
		}
	}()
	if !s.lock.TryLock() {
		if _, err := fmt.Fprintln(log, "waiting for another source build"); err != nil {
			return nil, err
		}
		s.lock.Lock()
	}
	defer s.lock.Unlock()

	// 2. 下载并解压源码；GitHub 不公布源码 tarball 的摘要。版本号形式的 ref 先按标签下载，标签不存在时再当作分支或提交。
	staging := filepath.Join(s.DataDirectory(), "staging")
	if err := os.MkdirAll(staging, 0o700); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp(staging, "source-")
	if err != nil {
		return nil, err
	}
	built := &Artifact{dir: dir}
	defer func() {
		if err != nil {
			err = errors.Join(err, built.Remove())
		}
	}()
	tarball := filepath.Join(dir, "source.tar.gz")
	file, err := os.Create(tarball)
	if err != nil {
		return nil, err
	}
	if prefix != "" {
		if _, err := fmt.Fprintln(log, "WARNING: Source archive is fetched through the GitHub download prefix without digest verification."); err != nil {
			return nil, errors.Join(err, file.Close())
		}
	}
	download := func(ref string) (int, error) {
		address := "https://github.com/" + req.Source + "/archive/" + ref + ".tar.gz"
		_, _ = fmt.Fprintf(log, "download %s\n", address)
		_, status, err := s.GitHub.CopyArchive(ctx, prefix, address, file, s.Limits.MaxArchiveBytes)
		return status, err
	}
	version, status := "", http.StatusNotFound
	if tag := strings.TrimPrefix(ref, "v"); manifest.ValidVersion(tag) {
		if status, err = download("refs/tags/" + ref); err == nil {
			version = tag
		}
	}
	if status == http.StatusNotFound {
		_, err = download(ref)
	}
	if err := errors.Join(err, file.Close()); err != nil {
		return nil, err
	}
	commit, err := archiveCommit(tarball)
	if err != nil {
		return nil, fmt.Errorf("read source commit: %w", err)
	}
	_, _ = fmt.Fprintf(log, "source %s@%s is commit %s\n", req.Source, ref, commit)
	if req.Expected != nil && req.Expected.Commit != commit {
		return nil, problem.Precondition("source changed; review the installation again")
	}
	built.Commit = commit
	source := filepath.Join(dir, "source")
	if err := unpackFile(tarball, source, s.Limits.MaxEntries, s.Limits.MaxExpandedBytes); err != nil {
		return nil, fmt.Errorf("unpack source: %w", err)
	}
	if version == "" {
		if version, err = stampCommit(filepath.Join(source, "plugin.yaml"), commit[:shortCommitLength]); err != nil {
			return nil, err
		}
	}

	if preview {
		raw, err := os.ReadFile(filepath.Join(source, "plugin.yaml"))
		if err != nil {
			return nil, err
		}
		project, err := manifest.ParseProject(raw)
		if err != nil {
			return nil, err
		}
		if project.Manifest.Source != "github.com/"+req.Source || project.Manifest.Version != version || (req.ID != "" && project.Manifest.ID != req.ID) {
			return nil, problem.Denied("source manifest does not match requested repository, version or ID")
		}
		if err := project.Manifest.CheckPlatform(runtime.GOOS, runtime.GOARCH); err != nil {
			return nil, problem.Precondition(err.Error())
		}
		built.Project = project.Manifest
		return built, nil
	}

	// 3. 为本机平台打包；cgo 关闭，模块经 goproxy 下载。
	toolchain, err := s.goToolchain(ctx, log)
	if err != nil {
		return nil, err
	}
	if runtime.GOOS == "linux" {
		threshold := s.Tuning.BuildMemoryWarnBelow
		if available, ok := availableBuildMemory(os.DirFS("/")); ok && available < threshold {
			if _, err := fmt.Fprintf(log, "WARNING: %d MiB of memory is available (below %d MiB). Small plugins build fine; components with large dependencies, such as LLM SDKs, may need about 2 GiB and can fail.\n", available>>20, threshold>>20); err != nil {
				return nil, err
			}
		}
	}
	if _, err := fmt.Fprintf(log, "build %s %s for %s/%s\n", req.Source, version, runtime.GOOS, runtime.GOARCH); err != nil {
		return nil, err
	}
	built.Archive, err = pluginkit.Pack(ctx, generate.Options{Dir: source, GOOS: runtime.GOOS, GOARCH: runtime.GOARCH, Toolchain: toolchain}, filepath.Join(dir, "out"))
	if err != nil {
		return nil, err
	}
	built.Version = version
	if _, err := fmt.Fprintf(log, "packed %s\n", filepath.Base(built.Archive)); err != nil {
		return nil, err
	}
	return built, nil
}

// archiveCommit 返回 GitHub 写在源码 tar.gz 开头 pax 全局头 comment 中的提交号；缺失或格式不符时返回错误。
func archiveCommit(archivePath string) (_ string, err error) {
	archive, err := os.Open(archivePath)
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, archive.Close()) }()
	compressed, err := gzip.NewReader(archive)
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, compressed.Close()) }()
	header, err := tar.NewReader(compressed).Next()
	if err != nil {
		return "", err
	}
	if header.Typeflag != tar.TypeXGlobalHeader {
		return "", errors.New("archive does not start with a pax global header")
	}
	commit := header.PAXRecords["comment"]
	if !commitName.MatchString(commit) {
		return "", fmt.Errorf("archive pax global header has an invalid commit %q", commit)
	}
	return commit, nil
}

// stampCommit 把 plugin.yaml 的 version 改为「原版本（去掉 build metadata）+commit」，返回新版本。
func stampCommit(name, commit string) (string, error) {
	raw, err := os.ReadFile(name)
	if err != nil {
		return "", fmt.Errorf("read source plugin.yaml: %w", err)
	}
	var document yaml.Node
	if err := yaml.Unmarshal(raw, &document); err != nil {
		return "", problem.Invalid("parse source plugin.yaml: " + err.Error())
	}
	if len(document.Content) == 1 && document.Content[0].Kind == yaml.MappingNode {
		fields := document.Content[0].Content
		for i := 0; i+1 < len(fields); i += 2 {
			if fields[i].Value == "version" {
				base, _, _ := strings.Cut(fields[i+1].Value, "+")
				version := base + "+" + commit
				if !manifest.ValidVersion(version) {
					return "", problem.Invalid(fmt.Sprintf("source plugin.yaml version %q is not SemVer", fields[i+1].Value))
				}
				fields[i+1].Value = version
				stamped, err := yaml.Marshal(&document)
				if err != nil {
					return "", err
				}
				return version, os.WriteFile(name, stamped, 0o600)
			}
		}
	}
	return "", problem.Invalid("source plugin.yaml has no version")
}

// unpackFile 解压 tar.gz 到新建的 dest，去掉所有条目共同的顶层目录（GitHub tarball 与 Go 发行版都有一层）。
// 只接受目录与普通文件，跳过 pax 全局头；路径须是规范相对路径。条目数与普通文件总字节数超过上限时失败。
// 失败时 dest 可能留有部分文件，由调用方删除。
func unpackFile(archivePath, dest string, maxEntries int, maxBytes int64) (err error) {
	// 1. 打开源码归档并创建空的目标目录，供解包写入。
	archive, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, archive.Close()) }()
	compressed, err := gzip.NewReader(archive)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, compressed.Close()) }()
	reader := tar.NewReader(compressed)
	if err := os.Mkdir(dest, 0o700); err != nil {
		return err
	}

	// 2. 逐条校验条目，在同一顶层目录内剥离该目录名，再按条目和展开大小限制写入。
	top := ""
	entries, expanded := 0, int64(0)
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if header.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		if entries++; entries > maxEntries {
			return errors.New("archive has too many entries")
		}

		name := strings.TrimSuffix(header.Name, "/")
		first, rest, _ := strings.Cut(name, "/")
		if top == "" {
			top = first
		}
		if first != top || strings.ContainsAny(name, "\\:\x00") || path.Clean(name) != name || !filepath.IsLocal(filepath.FromSlash(name)) {
			return fmt.Errorf("archive path %q is not under a single top-level directory", header.Name)
		}
		if rest == "" {
			continue
		}

		target := filepath.Join(dest, filepath.FromSlash(rest))
		switch header.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o700); err != nil {
				return err
			}
		case tar.TypeReg:
			if expanded += header.Size; expanded > maxBytes {
				return errors.New("archive expanded size exceeds the limit")
			}

			if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
				return err
			}
			mode := os.FileMode(0o600)
			if header.Mode&0o111 != 0 {
				mode = 0o700
			}
			file, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
			if err != nil {
				return err
			}

			_, copyErr := io.Copy(file, reader)
			if err := errors.Join(copyErr, file.Close()); err != nil {
				return err
			}
		default:
			return fmt.Errorf("archive entry %q is not a regular file or directory", header.Name)
		}
	}
}
