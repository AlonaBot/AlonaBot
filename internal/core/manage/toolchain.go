package manage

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
	"github.com/AlonaBot/AlonaBot/internal/adminapi"
	"github.com/AlonaBot/AlonaBot/internal/generate"
)

// 源码构建在 data_dir 下使用的目录。
const (
	toolchainDirectory = "toolchain" // 按需下载的 Go 发行版，GOROOT 为其中的 go/。
	cacheDirectory     = "cache"     // GOCACHE、GOMODCACHE、GOTMPDIR 与 HOME。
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

// dataDirectory 返回包含程序包与构建缓存的 Core 数据目录。
func (s *Service) dataDirectory() string { return filepath.Dir(s.opt.Packages) }

// goVersion 返回 Core 自身的 Go 发行版本，源码构建以同一版本作为起始工具链。
func goVersion() (string, error) {
	version := strings.Fields(runtime.Version())[0]
	if !strings.HasPrefix(version, "go1.") {
		return "", precondition("Core was built with a development Go toolchain " + version + "; source builds need a released Go version")
	}
	return version, nil
}

// installedGoVersion 返回已下载工具链 VERSION 文件的首行；未下载时为空串。
func (s *Service) installedGoVersion() (string, error) {
	raw, err := os.ReadFile(filepath.Join(s.dataDirectory(), toolchainDirectory, "go", "VERSION"))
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
func (s *Service) findHostGo(ctx context.Context) (hostGo, error) {
	command := exec.CommandContext(ctx, "go", "env", "-json", "GOROOT", "GOVERSION", "GOCACHE", "GOMODCACHE")
	command.Dir = s.dataDirectory()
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
// 调用方持有 s.builds。
func (s *Service) goToolchain(ctx context.Context, log io.Writer) (generate.Toolchain, error) {
	// 1. 选择本机的 Go；不可用时复用或下载版本一致的工具链。
	if runtime.GOOS == "windows" {
		return generate.Toolchain{}, &validate.Error{Code: pb.ErrorCode_ERROR_CODE_UNSUPPORTED, Message: "source builds are not supported on Windows"}
	}
	coreVersion, err := goVersion()
	if err != nil {
		return generate.Toolchain{}, err
	}
	data := s.dataDirectory()
	host, err := s.findHostGo(ctx)
	root := host.GOROOT
	if err != nil {
		if ctx.Err() != nil {
			return generate.Toolchain{}, ctx.Err()
		}
		_, _ = fmt.Fprintf(log, "no usable Go in PATH: %v\n", err)
		root = filepath.Join(data, toolchainDirectory, "go")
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
	cache := filepath.Join(data, cacheDirectory)
	paths := map[string]string{"GOCACHE": "go-build", "GOMODCACHE": "mod", "GOTMPDIR": "tmp", "HOME": "home"}
	v := s.opt.Tuning
	env := []string{"GOROOT=", "GOPATH=", "GOENV=off", "GOWORK=off", "GOFLAGS=-modcacherw -p=1", "GOTOOLCHAIN=" + coreVersion + "+auto", "CGO_ENABLED=0",
		fmt.Sprintf("GOMEMLIMIT=%dB", v.BuildMemorySoftLimit), fmt.Sprintf("GOGC=%d", v.BuildGOGC),
		"GOPROXY=" + s.opt.Settings.Settings().GoProxy, "TMPDIR=" + filepath.Join(cache, "tmp")}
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
	for name, value := range s.opt.BuildEnvironment {
		env = append(env, name+"="+value)
	}
	return generate.Toolchain{Go: filepath.Join(root, "bin", "go"), Env: env, Stderr: log, StallInterval: v.BuildStallInterval}, nil
}

// downloadGo 按下载目录的 JSON 列表核对大小与 SHA-256，解压后替换 data_dir/toolchain/go。
func (s *Service) downloadGo(ctx context.Context, version string, log io.Writer) (err error) {
	// 1. 从列表取得本机平台归档的摘要。
	base := s.opt.Settings.Settings().GoDownloadBase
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
	toolchains := filepath.Join(s.dataDirectory(), toolchainDirectory)
	if err := os.MkdirAll(toolchains, 0o700); err != nil {
		return err
	}
	staging, err := os.MkdirTemp(toolchains, ".download-")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(staging)) }()
	fmt.Fprintf(log, "download Go %s from %s (%d bytes)\n", version, base+name, size)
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
		return denied(fmt.Sprintf("%s does not match the size and SHA-256 in the Go download list", name))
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
	fmt.Fprintf(log, "installed Go %s at %s\n", version, root)
	return nil
}

// get 发送 GET 请求，非 200 响应返回带状态的错误；成功时由调用方关闭响应体。
func (s *Service) get(ctx context.Context, address string) (*http.Response, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	response, err := s.opt.HTTPClient.Do(request)
	if err != nil {
		return nil, err
	}
	if response.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(response.Body)
		return nil, errors.Join(fmt.Errorf("download %s: %s: %s", address, response.Status, body), response.Body.Close())
	}
	return response, nil
}

// buildEnvironment 描述源码构建使用的 Go，以及 data_dir 下工具链与缓存的磁盘占用，不含本机 Go 的目录。
type buildEnvironment struct {
	GoSource       string `json:"go_source"`  // host 或 downloaded；本机没有可用的 Go 且尚未下载时为空串。
	GoVersion      string `json:"go_version"` // 所用 Go 的安装版本；GoSource 为空时为空串。
	ToolchainBytes int64  `json:"toolchain_bytes"`
	CacheBytes     int64  `json:"cache_bytes"`
}

// buildEnvironment 返回源码构建将使用的 Go 及 data_dir 下工具链和构建缓存的占用。
func (s *Service) buildEnvironment(ctx context.Context) (buildEnvironment, error) {
	source := goSourceHost
	host, err := s.findHostGo(ctx)
	installed := host.GOVERSION
	if err != nil {
		if installed, err = s.installedGoVersion(); err != nil {
			return buildEnvironment{}, err
		}
		source = goSourceDownloaded
		if installed == "" {
			source = ""
		}
	}
	toolchain, err := directorySize(filepath.Join(s.dataDirectory(), toolchainDirectory))
	if err != nil {
		return buildEnvironment{}, err
	}
	cache, err := directorySize(filepath.Join(s.dataDirectory(), cacheDirectory))
	return buildEnvironment{GoSource: source, GoVersion: installed, ToolchainBytes: toolchain, CacheBytes: cache}, err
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

// buildEnvironmentRoutes 注册构建环境查询与缓存清理，清理时排除正在运行的源码构建。
func (s *Service) buildEnvironmentRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+adminapi.Prefix+"/core/build-environment", func(w http.ResponseWriter, r *http.Request) {
		result, err := s.buildEnvironment(r.Context())
		respond(w, result, err)
	})

	// part=toolchain 或 cache 只删除一部分，省略时两者都删除；源码构建运行时返回 412。
	mux.HandleFunc("DELETE "+adminapi.Prefix+"/core/build-environment", func(w http.ResponseWriter, r *http.Request) {
		// 1. 由 part 决定要清理的目录，省略时选择工具链和构建缓存。
		parts := []string{toolchainDirectory, cacheDirectory}
		switch part := r.URL.Query().Get("part"); part {
		case "":
		case toolchainDirectory, cacheDirectory:
			parts = []string{part}
		default:
			respond(w, nil, invalid("part must be toolchain or cache"))
			return
		}

		// 2. 持有构建锁时才删除所选目录；有源码构建运行时立即返回。
		doneWork, err := s.lifecycle.tryBeginWork()
		if err != nil {
			respond(w, nil, err)
			return
		}
		defer doneWork()
		if !s.builds.TryLock() {
			respond(w, nil, precondition("a source build is running"))
			return
		}

		var removeErr error
		for _, part := range parts {
			removeErr = errors.Join(removeErr, removeBuildDirectory(filepath.Join(s.dataDirectory(), part)))
		}
		s.builds.Unlock()
		if removeErr != nil {
			respond(w, nil, removeErr)
			return
		}

		// 3. 删除成功后读取清理后的构建环境，作为响应返回。
		result, err := s.buildEnvironment(r.Context())
		respond(w, result, err)
	})
}
