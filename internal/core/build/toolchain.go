package build

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"go/version"
	"io"
	"io/fs"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/build/generate"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
)

// 源码构建在 data_dir 下使用的目录。
const (
	ToolchainDirectory = "toolchain" // 按需下载的 Go 发行版，GOROOT 为其中的 go/。
	CacheDirectory     = "cache"     // GOCACHE、GOMODCACHE、GOTMPDIR 与 HOME。
	StagingDirectory   = "staging"   // 源码构建、下载与上传的暂存目录。
)

// 源码构建所用 Go 的来源。
const (
	goSourceHost       = "host"
	goSourceDownloaded = "downloaded"
)

// oldestHostGo 是首个支持 GOTOOLCHAIN 的版本；更早的 Go 不能切换到 Core 的版本。
const oldestHostGo = "go1.21"

// goRelease 是 Go 下载目录 JSON 列表（?mode=json&include=all）中的一个文件。
type goRelease struct {
	Version string `json:"version"`
	Files   []struct {
		Filename string `json:"filename"`
		SHA256   string `json:"sha256"`
		Size     int64  `json:"size"`
	} `json:"files"`
}

// DataDirectory 返回包含程序包与构建缓存的 Core 数据目录。
func (s *Builder) DataDirectory() string { return filepath.Dir(s.PackageDir) }

// goVersion 返回 Core 自身的 Go 发行版本，源码构建以同一版本作为起始工具链。
func goVersion() (string, error) {
	version := strings.Fields(runtime.Version())[0]
	if !strings.HasPrefix(version, "go1.") {
		return "", problem.Precondition("Core was built with a development Go toolchain " + version + "; source builds need a released Go version")
	}
	return version, nil
}

// installedGoVersion 返回已下载工具链 VERSION 文件的首行；未下载时为空串。
func (s *Builder) installedGoVersion() (string, error) {
	raw, err := os.ReadFile(filepath.Join(s.DataDirectory(), ToolchainDirectory, "go", "VERSION"))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	installed, _, _ := strings.Cut(string(raw), "\n")
	return installed, nil
}

// hostGo 记录 PATH 中 go 命令报告的安装目录、版本与缓存目录，字段名与 go env 的键一致。
type hostGo struct{ GOROOT, GOVERSION, GOCACHE, GOMODCACHE string }

// findHostGo 在数据目录中查询 PATH 里的 go，只读取本机版本，不触发工具链下载；没有可用的 Go 时返回原因。
func (s *Builder) findHostGo(ctx context.Context) (hostGo, error) {
	command := exec.CommandContext(ctx, "go", "env", "-json", "GOROOT", "GOVERSION", "GOCACHE", "GOMODCACHE")
	command.Dir = s.DataDirectory()
	command.Env = append(command.Environ(), "GOTOOLCHAIN=local")
	var stderr bytes.Buffer
	command.Stderr = &stderr
	output, err := command.Output()
	if err != nil {
		return hostGo{}, fmt.Errorf("%w %s", err, bytes.TrimSpace(stderr.Bytes()))
	}
	var host hostGo
	if err := json.Unmarshal(output, &host); err != nil {
		return hostGo{}, fmt.Errorf("decode go env: %w", err)
	}
	if version.Compare(host.GOVERSION, oldestHostGo) < 0 {
		return hostGo{}, fmt.Errorf("%s at %s is older than %s", host.GOVERSION, host.GOROOT, oldestHostGo)
	}
	return host, nil
}

// goToolchain 返回源码构建使用的 go 命令与隔离环境。优先使用本机的 Go 及其已有缓存，没有时使用按需下载的工具链。
// 调用方持有 s.lock。
func (s *Builder) goToolchain(ctx context.Context, log io.Writer) (generate.Toolchain, error) {
	// 1. 选择本机的 Go；不可用时复用或下载版本一致的工具链。
	if runtime.GOOS == "windows" {
		return generate.Toolchain{}, &validate.Error{Code: pb.ErrorCode_ERROR_CODE_UNSUPPORTED, Message: "source builds are not supported on Windows"}
	}
	coreVersion, err := goVersion()
	if err != nil {
		return generate.Toolchain{}, err
	}
	data := s.DataDirectory()
	host, err := s.findHostGo(ctx)
	root := host.GOROOT
	if err != nil {
		if ctx.Err() != nil {
			return generate.Toolchain{}, ctx.Err()
		}
		_, _ = fmt.Fprintf(log, "no usable Go in PATH: %v\n", err)
		root = filepath.Join(data, ToolchainDirectory, "go")
		installed, err := s.installedGoVersion()
		if err != nil {
			return generate.Toolchain{}, err
		}
		if installed != coreVersion {
			if err := s.downloadGo(ctx, coreVersion, log); err != nil {
				return generate.Toolchain{}, err
			}
		}
	} else {
		_, _ = fmt.Fprintf(log, "use %s at %s to build with %s\n", host.GOVERSION, root, coreVersion)
	}

	// 2. 缓存与临时目录缺省放在 data_dir 下，不读取本机的其他 Go 设置。组件不能由比 Core 更新的 Go 编译，因此指定 Core 的版本。
	cache := filepath.Join(data, CacheDirectory)
	paths := map[string]string{"GOCACHE": "go-build", "GOMODCACHE": "mod", "GOTMPDIR": "tmp", "HOME": "home"}
	v := s.Tuning
	env := []string{"GOROOT=", "GOPATH=", "GOENV=off", "GOWORK=off", "GOFLAGS=-modcacherw -p=1", "GOTOOLCHAIN=" + coreVersion + "+auto", "CGO_ENABLED=0",
		fmt.Sprintf("GOMEMLIMIT=%dB", v.BuildMemorySoftLimit), fmt.Sprintf("GOGC=%d", v.BuildGOGC),
		"GOPROXY=" + s.Settings.Settings().GoProxy, "TMPDIR=" + filepath.Join(cache, "tmp")}
	for name, directory := range paths {
		path := filepath.Join(cache, directory)
		if err := os.MkdirAll(path, 0o700); err != nil {
			return generate.Toolchain{}, err
		}
		env = append(env, name+"="+path)
	}
	// 本机缓存已存在时才复用；同名变量以后面的为准。
	for name, path := range map[string]string{"GOCACHE": host.GOCACHE, "GOMODCACHE": host.GOMODCACHE} {
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			_, _ = fmt.Fprintf(log, "reuse %s %s\n", name, path)
			env = append(env, name+"="+path)
			if name == "GOMODCACHE" {
				// 不改变本机模块缓存缺省的只读权限。
				env = append(env, "GOFLAGS=-p=1")
			}
		}
	}
	for name, value := range s.BuildEnvironment {
		env = append(env, name+"="+value)
	}
	return generate.Toolchain{Go: filepath.Join(root, "bin", "go"), Env: env, Stderr: log, StallInterval: v.BuildStallInterval}, nil
}

// downloadGo 按下载目录的 JSON 列表核对大小与 SHA-256，解压后替换 data_dir/toolchain/go。
func (s *Builder) downloadGo(ctx context.Context, version string, log io.Writer) (err error) {
	// 1. 从列表取得本机平台归档的摘要。
	base := s.Settings.Settings().GoDownloadBase
	name := version + "." + runtime.GOOS + "-" + runtime.GOARCH + ".tar.gz"
	listing := base + "?mode=json&include=all"
	response, err := s.get(ctx, listing)
	if err != nil {
		return err
	}
	var releases []goRelease
	decodeErr := json.NewDecoder(response.Body).Decode(&releases)
	if err := errors.Join(decodeErr, response.Body.Close()); err != nil {
		return fmt.Errorf("read Go download list %s: %w", listing, err)
	}
	var want []byte
	var size int64
	for _, release := range releases {
		for _, file := range release.Files {
			if release.Version == version && file.Filename == name {
				want, err = hex.DecodeString(file.SHA256)
				if err != nil || len(want) != sha256.Size {
					return fmt.Errorf("invalid SHA-256 for %s in %s", name, listing)
				}
				size = file.Size
			}
		}
	}
	if want == nil {
		return fmt.Errorf("no %s in Go download list %s", name, listing)
	}

	// 2. 下载到工具链目录下的临时文件，核对后解压到临时目录，最后整体替换。
	toolchains := filepath.Join(s.DataDirectory(), ToolchainDirectory)
	if err := os.MkdirAll(toolchains, 0o700); err != nil {
		return err
	}
	staging, err := os.MkdirTemp(toolchains, ".download-")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(staging)) }()
	if _, err := fmt.Fprintf(log, "download Go %s from %s (%d bytes)\n", version, base+name, size); err != nil {
		return err
	}
	response, err = s.get(ctx, base+name)
	if err != nil {
		return err
	}
	archive := filepath.Join(staging, name)
	file, err := os.Create(archive)
	if err != nil {
		return errors.Join(err, response.Body.Close())
	}
	hash := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(file, hash), response.Body)
	if err := errors.Join(copyErr, response.Body.Close(), file.Close()); err != nil {
		return fmt.Errorf("download %s: %w", base+name, err)
	}
	if n != size || !bytes.Equal(hash.Sum(nil), want) {
		return problem.Denied(fmt.Sprintf("%s does not match the size and SHA-256 in the Go download list", name))
	}
	tree := filepath.Join(staging, "go")
	if err := unpackFile(archive, tree, math.MaxInt, math.MaxInt64); err != nil {
		return fmt.Errorf("unpack %s: %w", name, err)
	}
	root := filepath.Join(toolchains, "go")
	if err := os.RemoveAll(root); err != nil {
		return err
	}
	if err := os.Rename(tree, root); err != nil {
		return err
	}
	_, err = fmt.Fprintf(log, "installed Go %s at %s\n", version, root)
	return err
}

// get 发送 GET 请求，非 200 响应返回带状态的错误；成功时由调用方关闭响应体。
func (s *Builder) get(ctx context.Context, address string) (*http.Response, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	response, err := s.HTTPClient.Do(request)
	if err != nil {
		return nil, err
	}
	if response.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(response.Body)
		return nil, errors.Join(fmt.Errorf("download %s: %s: %s", address, response.Status, body), response.Body.Close())
	}
	return response, nil
}

// BuildEnvironment 描述源码构建使用的 Go，以及 data_dir 下工具链与缓存的磁盘占用，不含本机 Go 的目录。
type BuildEnvironment struct {
	GoSource       string `json:"go_source"`  // host 或 downloaded；本机没有可用的 Go 且尚未下载时为空串。
	GoVersion      string `json:"go_version"` // 所用 Go 的安装版本；GoSource 为空时为空串。
	ToolchainBytes int64  `json:"toolchain_bytes"`
	CacheBytes     int64  `json:"cache_bytes"`
}

// InspectEnvironment 返回源码构建将使用的 Go 及 data_dir 下工具链和构建缓存的占用。
func (s *Builder) InspectEnvironment(ctx context.Context) (BuildEnvironment, error) {
	source := goSourceHost
	host, err := s.findHostGo(ctx)
	installed := host.GOVERSION
	if err != nil {
		if installed, err = s.installedGoVersion(); err != nil {
			return BuildEnvironment{}, err
		}
		source = goSourceDownloaded
		if installed == "" {
			source = ""
		}
	}
	toolchain, err := directorySize(filepath.Join(s.DataDirectory(), ToolchainDirectory))
	if err != nil {
		return BuildEnvironment{}, err
	}
	cache, err := s.CacheAndStagingBytes()
	return BuildEnvironment{GoSource: source, GoVersion: installed, ToolchainBytes: toolchain, CacheBytes: cache}, err
}

// CleanEnvironment 与源码构建共用互斥锁，删除完成后重新统计磁盘占用。
func (s *Builder) CleanEnvironment(ctx context.Context, part string) (BuildEnvironment, error) {
	if part != "" && part != ToolchainDirectory && part != CacheDirectory {
		return BuildEnvironment{}, problem.Invalid("part must be toolchain or cache")
	}
	cleanToolchain := part == "" || part == ToolchainDirectory
	cleanCache := part == "" || part == CacheDirectory
	if cleanCache {
		if _, _, err := s.CleanBuildCache(); err != nil {
			return BuildEnvironment{}, err
		}
	}
	if cleanToolchain {
		done, err := s.Gate.TryBeginWork()
		if err != nil {
			return BuildEnvironment{}, err
		}
		defer done()
		if !s.lock.TryLock() {
			return BuildEnvironment{}, problem.Precondition("a source build is running")
		}
		err = removeBuildDirectory(filepath.Join(s.DataDirectory(), ToolchainDirectory))
		s.lock.Unlock()
		if err != nil {
			return BuildEnvironment{}, err
		}
	}
	return s.InspectEnvironment(ctx)
}

// CacheAndStagingBytes 返回 data_dir 下构建缓存与暂存目录的合计字节数。
func (s *Builder) CacheAndStagingBytes() (int64, error) {
	cache, err := directorySize(filepath.Join(s.DataDirectory(), CacheDirectory))
	if err != nil {
		return 0, err
	}
	staging, err := directorySize(filepath.Join(s.DataDirectory(), StagingDirectory))
	if err != nil {
		return 0, err
	}
	return cache + staging, nil
}

// CleanBuildCache 在无活跃生命周期操作、组件任务或源码构建时清空构建缓存与暂存目录内容。
func (s *Builder) CleanBuildCache() (freed int64, remaining int64, err error) {
	const action = "clean_build_cache"
	if err := s.Gate.TryAcquireLifecycle(action); err != nil {
		return 0, 0, err
	}
	defer s.Gate.Release(action)
	if !s.lock.TryLock() {
		return 0, 0, problem.Precondition("a source build is running")
	}
	defer s.lock.Unlock()

	before, err := s.CacheAndStagingBytes()
	if err != nil {
		return 0, 0, err
	}
	var removeErr error
	for _, name := range []string{CacheDirectory, StagingDirectory} {
		dir := filepath.Join(s.DataDirectory(), name)
		removeErr = errors.Join(removeErr, removeBuildDirectory(dir))
	}
	after, statErr := s.CacheAndStagingBytes()
	if statErr != nil {
		return 0, 0, errors.Join(removeErr, statErr)
	}
	freed = max(int64(0), before-after)
	return freed, after, removeErr
}

// removeBuildDirectory 删除 root。Go 切换版本时下载的工具链目录是只读的，因此先恢复目录的写权限；不跟随符号链接。
func removeBuildDirectory(root string) error {
	err := filepath.WalkDir(root, func(name string, entry fs.DirEntry, err error) error {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil || !entry.IsDir() {
			return err
		}
		return os.Chmod(name, 0o700)
	})
	return errors.Join(err, os.RemoveAll(root))
}

// directorySize 累加目录内普通文件的字节数，目录不存在时返回零。
func directorySize(root string) (int64, error) {
	var total int64
	err := filepath.WalkDir(root, func(_ string, entry fs.DirEntry, err error) error {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil || !entry.Type().IsRegular() {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		total += info.Size()
		return nil
	})
	return total, err
}
