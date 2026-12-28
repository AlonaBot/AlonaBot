//go:build unix

package main

import (
	"archive/zip"
	"bytes"
	"database/sql"
	"debug/buildinfo"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/core/packages"
	"github.com/AlonaBot/AlonaBot/internal/shared/tune"
)

const (
	externalResourceSDK     = "github.com/AlonaBot/AlonaBot"
	externalResourceVersion = "v0.0.0-resource-fixture"
)

// TestExternalResourceBuild 验证外部工程用缓存 SDK 与工作区 SDK 构建和启动组件。
func TestExternalResourceBuild(t *testing.T) {
	// 1. 从文件代理发布候选，在独立工程准备作者 main、薄入口与库应用。
	repo, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	externalResourceProxy(t, repo, root)
	app := filepath.Join(root, "author")
	if err := os.CopyFS(app, os.DirFS(filepath.Join(repo, "examples/devbot"))); err != nil {
		t.Fatal(err)
	}
	plugin, adapter := filepath.Join(app, "plugin"), filepath.Join(app, "adapter")
	standalone := filepath.Join(root, "standalone")
	if err := os.CopyFS(standalone, os.DirFS(plugin)); err != nil {
		t.Fatal(err)
	}

	wrapper := filepath.Join(root, "wrapper")
	if err := os.Mkdir(wrapper, 0o700); err != nil {
		t.Fatal(err)
	}
	const wrapperPath = "example.com/streamwrapper"
	mod := fmt.Sprintf("go 1.27.5\n\nrequire %s %s\n", externalResourceSDK, externalResourceVersion)
	developmentWrite(t, filepath.Join(wrapper, "go.mod"), "module "+wrapperPath+"\n\n"+mod)
	developmentWrite(t, filepath.Join(wrapper, "wrapper.go"), externalStreamWrapper)
	mod += "require " + wrapperPath + " v0.0.0\n"
	sum := developmentRead(t, filepath.Join(repo, "go.sum"))
	for dir, name := range map[string]string{app: "author", standalone: "standalone"} {
		developmentWrite(t, filepath.Join(dir, "go.mod"), "module example.com/"+name+"\n\n"+mod+"replace "+wrapperPath+" => ../wrapper\n")
		developmentWrite(t, filepath.Join(dir, "go.sum"), string(sum))
	}
	developmentWrite(t, filepath.Join(app, "main.go"), externalResourceApp)
	for dir, identity := range map[string][2]string{plugin: {"plugin", "example.com/author/plugin"}, standalone: {"main", "main"}} {
		path := filepath.Join(dir, "plugin.go")
		const constructor = "p := sdk.NewPlugin(component.FromFS(projectFiles))"
		source := string(developmentRead(t, path))
		if !strings.Contains(source, constructor) {
			t.Fatalf("%s: probe could not find the plugin constructor", path)
		}
		source = strings.Replace(source, constructor, constructor+"\n registerResourceProbe(p)", 1)
		if identity[0] == "main" {
			source = strings.Replace(source, "package plugin", "package main", 1)
			developmentWrite(t, filepath.Join(dir, "main.go"), externalResourceMain)
		}
		developmentWrite(t, path, source)
		developmentWrite(t, filepath.Join(dir, "resource_probe.go"), "package "+identity[0]+"\n"+strings.ReplaceAll(externalResourceProbe, "PROBE_ENTRY", identity[1]))
	}
	for _, dir := range []string{app, standalone} {
		externalResourceCommand(t, dir, "go", "mod", "tidy")
	}

	cache := externalResourceCommand(t, app, "go", "list", "-m", "-f", "{{.Dir}}", externalResourceSDK)
	if !strings.HasPrefix(cache, filepath.Join(root, "modcache")+string(filepath.Separator)) {
		t.Fatalf("expected SDK from GOMODCACHE, selected %q", cache)
	}
	originals := make(map[string][]byte)
	for _, path := range []string{
		filepath.Join(cache, "go.mod"), filepath.Join(cache, "internal/shared/componentresources/lookup.go"),
		filepath.Join(cache, "examples/devbot/plugin/sql/startup.sql"),
		filepath.Join(app, "main.go"), filepath.Join(app, "go.mod"), filepath.Join(app, "go.sum"),
		filepath.Join(standalone, "main.go"), filepath.Join(standalone, "go.mod"), filepath.Join(standalone, "go.sum"),
		filepath.Join(adapter, "adapter.go"), filepath.Join(plugin, "plugin.go"),
	} {
		originals[path] = developmentRead(t, path)
	}

	// 2. 启动缓存 SDK 构建的作者 main 和薄入口，通过真实 Session 检查资源与调用。
	cli := filepath.Join(binDir, "alonabot")
	data := t.TempDir()
	settings := string(developmentRead(t, filepath.Join(app, "core_config.example.json")))
	settings = strings.ReplaceAll(settings, `"127.0.0.1:7650"`, `"127.0.0.1:0"`)
	t.Setenv("DEVBOT_OUTPUT", filepath.Join(data, "sent-one"))
	developmentWrite(t, filepath.Join(data, "core_config.json"), settings)
	c := startDevelopmentCore(t, data, standalone, adapter)
	c.waitActivation("alonabot-plugin-devbot")
	c.waitActivation("alonabot-adapter-devbot")
	waitDevbotReply(t, c, data, "/stream sample", "Hello from devbot!:sample:sample")
	stopTestCore(t, c)

	pack := t.TempDir()
	externalResourceCommand(t, standalone, cli, "pack", "--out", pack)
	assertExternalResourceArchive(t, pack)

	artifact := t.TempDir()
	externalResourceCommand(t, app, cli, "build", "--out", artifact)
	externalResourceVerifyApp(t, filepath.Join(artifact, "author"))

	// 3. 工作区 use 改选本地 SDK，原有相对 replace 仍指向同一份包装器。
	relative, err := filepath.Rel(root, repo)
	if err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(root, "go.work")
	developmentWrite(t, work, fmt.Sprintf("go 1.27.5\n\nuse (\n ./author\n %q\n)\nreplace %s => ./wrapper\n", relative, wrapperPath))
	workSum := work + ".sum"
	developmentWrite(t, workSum, string(originals[filepath.Join(app, "go.sum")]))
	t.Setenv("GOWORK", work)
	externalResourceCommand(t, app, "go", "work", "vendor")
	originals[work] = developmentRead(t, work)
	originals[workSum] = developmentRead(t, workSum)
	vendorMetadata := filepath.Join(root, "vendor", "modules.txt")
	originals[vendorMetadata] = developmentRead(t, vendorMetadata)
	externalResourceCommand(t, app, cli, "build", "--out", artifact)
	externalResourceVerifyApp(t, filepath.Join(artifact, "author"))

	for path, want := range originals {
		if got := developmentRead(t, path); !bytes.Equal(got, want) {
			t.Errorf("author or SDK file changed: %s", path)
		}
	}
	for _, dir := range []string{app, standalone, adapter, plugin} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), ".alonabot-") || strings.HasPrefix(entry.Name(), "alonabot_") {
				t.Errorf("temporary source entry in %s: %s", dir, entry.Name())
			}
		}
	}

	// 4. 用普通 Go 编译确认资源包遵守外部模块的 internal 可见性。
	probe := filepath.Join(app, "internal_probe.go")
	developmentWrite(t, probe, "package main\nimport _ \""+externalResourceSDK+"/internal/shared/componentresources\"\n")
	command := exec.CommandContext(t.Context(), "go", "build", ".")
	command.Dir = app
	output, err := command.CombinedOutput()
	if err == nil || !strings.Contains(string(output), "use of internal package") {
		t.Fatalf("internal resource visibility: %v\n%s", err, output)
	}
}

// assertExternalResourceArchive 核对正式归档的角色、实际二进制构建信息和所选 SDK 版本。
func assertExternalResourceArchive(t *testing.T, dir string) {
	t.Helper()
	entries, err := filepath.Glob(filepath.Join(dir, "*.tar.gz"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("external component archive: %v %v", entries, err)
	}
	staged, err := packages.Preflight(packages.Input{
		Source: externalResourceSDK, OS: runtime.GOOS, Arch: runtime.GOARCH, ArchivePath: entries[0],
	}, t.TempDir(), packages.NewLimits(tune.Defaults()))
	if err != nil {
		t.Fatal(err)
	}
	if staged.Manifest.ID != "alonabot-plugin-devbot" || staged.Manifest.Role != "plugin" {
		t.Fatalf("external component identity: %+v", staged.Manifest)
	}
	info, err := buildinfo.ReadFile(filepath.Join(staged.Dir, staged.Manifest.Entrypoint))
	if err != nil {
		t.Fatal(err)
	}
	for _, dependency := range info.Deps {
		if dependency.Path == externalResourceSDK && dependency.Version == externalResourceVersion && dependency.Replace != nil {
			return
		}
	}
	t.Fatalf("cached SDK selection missing in component build info:\n%s", info)
}

// externalResourceProxy 为外部工程配置隔离缓存和文件代理，包含候选源码、资产及其依赖。
func externalResourceProxy(t *testing.T, repo, root string) {
	t.Helper()

	// 1. 用外层代理补齐 tidy 和跨平台 vendor 需要的模块，下载结果只写入缓存和临时模块。
	t.Setenv("GOWORK", "off")
	dependencies := t.TempDir()
	module := developmentRead(t, filepath.Join(repo, "go.mod"))
	developmentWrite(t, filepath.Join(dependencies, "go.mod"), string(module))
	developmentWrite(t, filepath.Join(dependencies, "go.sum"), string(developmentRead(t, filepath.Join(repo, "go.sum"))))
	externalResourceCommand(t, dependencies, "go", "mod", "download", "all")
	goRoot := externalResourceCommand(t, repo, "go", "env", "GOROOT")
	cache := externalResourceCommand(t, repo, "go", "env", "GOMODCACHE")

	// 2. 发布候选源码和资产，让独立工程经模块代理选用候选 SDK。
	proxy := filepath.Join(root, "proxy")
	version := filepath.Join(proxy, "github.com", "!alona!bot", "!alona!bot", "@v", externalResourceVersion)
	if err := os.MkdirAll(filepath.Dir(version), 0o700); err != nil {
		t.Fatal(err)
	}
	developmentWrite(t, version+".mod", string(module))
	developmentWrite(t, version+".info", fmt.Sprintf(`{"Version":%q,"Time":%q}`, externalResourceVersion, time.Unix(0, 0).UTC().Format(time.RFC3339)))
	file, err := os.Create(version + ".zip")
	if err != nil {
		t.Fatal(err)
	}
	archive := zip.NewWriter(file)
	for _, name := range []string{"LICENSE", "go.mod", "go.sum", "contracts", "sdk", "internal", "embedded", "plugintest", "examples/devbot"} {
		if err := fs.WalkDir(os.DirFS(repo), name, func(name string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			dest, err := archive.Create(externalResourceSDK + "@" + externalResourceVersion + "/" + name)
			if err != nil {
				return err
			}
			source, err := os.Open(filepath.Join(repo, name))
			if err != nil {
				return err
			}
			_, copyErr := io.Copy(dest, source)
			return errors.Join(copyErr, source.Close())
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(archive.Close(), file.Close()); err != nil {
		t.Fatal(err)
	}

	// 3. 后续命令使用独立缓存，仅从候选代理和已准备的依赖缓存取模块。
	proxyURL := func(path string) string { return (&url.URL{Scheme: "file", Path: path}).String() }
	t.Setenv("PATH", filepath.Join(goRoot, "bin")+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GOMODCACHE", filepath.Join(root, "modcache"))
	t.Setenv("GOSUMDB", "off")
	t.Setenv("GOFLAGS", "-modcacherw")
	t.Setenv("GOPROXY", proxyURL(proxy)+","+proxyURL(filepath.Join(cache, "cache", "download")))
}

// externalResourceCommand 执行外部工程的真实工具链或 CLI，失败时保留诊断。
func externalResourceCommand(t *testing.T, dir, executable string, args ...string) string {
	t.Helper()
	command := exec.CommandContext(t.Context(), executable, args...)
	command.Dir = dir
	var stderr bytes.Buffer
	command.Stderr = &stderr
	output, err := command.Output()
	if err != nil {
		t.Fatalf("%s %v: %v\n%s%s", executable, args, err, output, &stderr)
	}
	return strings.TrimSpace(string(output))
}

// externalResourceVerifyApp 启动同一进程中的两个 Core，核对各插件启动回调写入本次配置。
func externalResourceVerifyApp(t *testing.T, executable string) {
	t.Helper()
	var dirs []string
	for _, label := range []string{"first", "second"} {
		dir := t.TempDir()
		plugin := filepath.Join(dir, "plugins", "alonabot-plugin-devbot")
		if err := os.MkdirAll(plugin, 0o700); err != nil {
			t.Fatal(err)
		}
		developmentWrite(t, filepath.Join(plugin, "config.json"), fmt.Sprintf(`{"greetings":[{"text":%q}]}`, label))
		dirs = append(dirs, dir)
	}
	externalResourceCommand(t, dirs[0], executable, dirs...)
	for i, dir := range dirs {
		database := filepath.Join(dir, "plugins", "alonabot-plugin-devbot", "dev.sqlite")
		db, err := sql.Open("sqlite", "file:"+database+"?mode=ro")
		if err != nil {
			t.Fatal(err)
		}
		var greeting string
		err = db.QueryRow("SELECT greeting FROM startup").Scan(&greeting)
		if err := errors.Join(err, db.Close()); err != nil {
			t.Fatal(err)
		}
		if want := []string{"first", "second"}[i]; greeting != want {
			t.Errorf("Core %d startup greeting = %q, want %q", i, greeting, want)
		}
	}
}

const externalResourceMain = `package main

import "github.com/AlonaBot/AlonaBot/sdk"

func main() {
	if err := sdk.Run(New()); err != nil { panic(err) }
}
`

const externalResourceApp = `package main

import (
	"context"
	"errors"
	"os"
	"sync"

	"example.com/author/adapter"
	"example.com/author/plugin"
	"github.com/AlonaBot/AlonaBot/embedded"
)

func main() {
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	cores := make([]*embedded.Core, len(os.Args)-1)
	failures := make([]error, len(cores))
	var starts sync.WaitGroup
	for i, dir := range os.Args[1:] {
		starts.Go(func() {
			cores[i], failures[i] = embedded.New().DataDir(dir).Listen("127.0.0.1:0").Plugin(plugin.New()).Adapter(adapter.New()).Start(ctx)
		})
	}
	starts.Wait()
	stop()
	for i, core := range cores {
		if core != nil {
			failures[i] = core.Wait()
		}
	}
	if err := errors.Join(failures...); err != nil { panic(err) }
}
`

const externalStreamWrapper = `package streamwrapper

import (
	"github.com/AlonaBot/AlonaBot/sdk"
	"github.com/AlonaBot/AlonaBot/sdk/rpc"
 "github.com/AlonaBot/AlonaBot/sdk/permission/caller"
)

func Register[In, Delta, Out any](p *sdk.Plugin, handler func(*sdk.RPCContext, In, func(Delta) error) (Out, error)) {
	decl := rpc.StreamJSON[In, Delta, Out]("/probe")
	p.RPCStream(decl).Permission(caller.Any).Reentrant().Handle(handler)
}
`

const externalResourceProbe = `
import (
	"fmt"
	"slices"

	"example.com/streamwrapper"
	"github.com/AlonaBot/AlonaBot/sdk"
	"github.com/AlonaBot/AlonaBot/sdk/command"
	"github.com/AlonaBot/AlonaBot/sdk/rpc"
)

type Input struct { Text string }
type Args = Input
type Delta struct { Text string }
type Output struct { Text string }

func registerResourceProbe(p *sdk.Plugin) {
	streamwrapper.Register(p, func(_ *sdk.RPCContext, in Args, emit func(Delta) error) (Output, error) {
		return Output{Text: in.Text}, emit(Delta{Text: in.Text})
	})
	p.Command("stream").Handle(func(c *sdk.CommandContext, value string) error {
		commands, err := command.List(c)
		if err != nil { return err }
		if !slices.ContainsFunc(commands, func(e command.Entry) bool {
			return e.PluginID == "alonabot-plugin-devbot" && len(e.Path) == 1 && e.Path[0] == "stream" && len(e.Params) == 1 && e.Params[0].Name == "value"
		}) { return fmt.Errorf("missing generated parameter name: %v", commands) }
		const target = "alonabot-plugin-devbot/probe"
		descriptions, err := rpc.Discover(c, rpc.Filter{})
		if err != nil { return err }
		if !slices.ContainsFunc(descriptions, func(d rpc.Descriptor) bool {
			return d.Target == target && d.InputSchemaID == "PROBE_ENTRY.Input" && d.DeltaSchemaID == "PROBE_ENTRY.Delta" && d.OutputSchemaID == "PROBE_ENTRY.Output" &&
				d.InputSchemaVersion == 1 && d.DeltaSchemaVersion == 1 && d.OutputSchemaVersion == 1
		}) { return fmt.Errorf("missing generated stream description: %v", descriptions) }
		var delta string
		out, err := rpc.StreamJSON[Args, Delta, Output](target).Call(c, Args{Text: value}, func(event Delta) error {
			delta = event.Text
			return nil
		})
		if err != nil { return err }
		return c.Reply(c.T("hello") + ":" + delta + ":" + out.Text)
	})
}
`
