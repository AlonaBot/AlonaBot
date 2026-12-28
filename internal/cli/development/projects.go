package development

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	"github.com/AlonaBot/AlonaBot/internal/core/build/generate"
	"github.com/AlonaBot/AlonaBot/internal/core/build/pluginkit"
	"github.com/AlonaBot/AlonaBot/internal/core/component/launch"
	"github.com/AlonaBot/AlonaBot/internal/core/packages"
	"github.com/AlonaBot/AlonaBot/internal/shared/componentresources"
)

// project 保存已核对的工程身份、首个启动描述及热重载用的文件快照。
type project struct {
	dir, assets string
	manifest    *manifest.Manifest
	native      bool
	initial     launch.Development
	sources     map[string]string
	config      string
}

// Projects 拥有一次 CLI 启动的工程、开发产物及热重载快照。
type Projects struct {
	dataDir, output string
	projects        []project
}

// Prepare 扫描目录并构建启动产物。省略目录时，仅在当前目录有 plugin.yaml 时选择它。
func Prepare(ctx context.Context, dirs []string, dataDir string) (_ *Projects, err error) {
	if len(dirs) == 0 {
		if _, err := os.Stat("plugin.yaml"); err == nil {
			dirs = []string{"."}
		} else if errors.Is(err, os.ErrNotExist) {
			return &Projects{}, nil
		} else {
			return nil, err
		}
	}
	dataDir, err = filepath.Abs(dataDir)
	if err != nil {
		return nil, err
	}

	// 1. 只准备构建目录。通过协议检查之后再由 Core 打开状态库。
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, err
	}
	p := &Projects{}
	defer func() {
		if err != nil {
			if closeErr := p.Close(); closeErr != nil {
				err = errors.Join(err, closeErr)
			}
		}
	}()
	p.dataDir, err = filepath.EvalSymlinks(dataDir)
	if err != nil {
		return nil, err
	}
	p.projects, err = scanProjects(ctx, dirs)
	if err != nil {
		return nil, err
	}

	// 2. 每份描述使用独立发布目录，重建失败或依赖拒绝时原 Session 仍可复用旧产物。
	for i := range p.projects {
		entry := &p.projects[i]
		if !entry.native {
			continue
		}
		if p.output == "" {
			root := filepath.Join(p.dataDir, "dev", "bin")
			if err := os.MkdirAll(root, 0o700); err != nil {
				return nil, err
			}
			p.output, err = os.MkdirTemp(root, "run-")
			if err != nil {
				return nil, err
			}
		}
		entry.sources, err = developmentSources(entry.dir, p.dataDir)
		if err != nil {
			return nil, err
		}
		entry.initial, err = buildNative(ctx, entry, p.output)
		if err != nil {
			return nil, err
		}
		entry.config, err = developmentConfig(p.dataDir, entry.manifest.ID)
		if err != nil {
			return nil, err
		}
	}
	return p, nil
}

// scanProjects 按作者清单检查目录、组件身份和 WebUI 根目录的唯一性。
func scanProjects(ctx context.Context, dirs []string) ([]project, error) {
	projects := make([]project, 0, len(dirs))
	seen := make(map[string]bool)
	ids := make(map[string]bool)
	webUI := false
	for _, dir := range dirs {
		// 1. 解析工程目录真实路径，避免同一目录经不同路径重复登记。
		dir, err := filepath.Abs(dir)
		if err != nil {
			return nil, err
		}
		dir, err = filepath.EvalSymlinks(dir)
		if err != nil {
			return nil, err
		}
		if seen[dir] {
			return nil, fmt.Errorf("duplicate development directory %s", dir)
		}
		seen[dir] = true

		// 2. 读取作者 manifest，检查组件 ID 和开发 WebUI 的唯一性。
		m, err := authorManifest(dir)
		if err != nil {
			return nil, err
		}
		if ids[m.ID] {
			return nil, fmt.Errorf("duplicate component ID %s", m.ID)
		}
		ids[m.ID] = true

		entry := project{dir: dir, manifest: m, native: true}
		if m.Role == manifest.RoleWebUI {
			if webUI {
				return nil, errors.New("only one development WebUI directory is allowed")
			}
			webUI = true
			entry.assets = filepath.Join(dir, filepath.FromSlash(m.Assets))
			static, err := pluginkit.CheckStaticWebUI(ctx, generate.Options{Dir: dir})
			if err != nil {
				return nil, err
			}
			entry.native = !static
		}

		projects = append(projects, entry)
	}
	return projects, nil
}

// authorManifest 读取工程目录中的作者声明。
func authorManifest(dir string) (*manifest.Manifest, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "plugin.yaml"))
	if err != nil {
		return nil, err
	}
	parsed, err := manifest.ParseProject(raw)
	if err != nil {
		return nil, err
	}
	return parsed.Manifest, nil
}

// buildNative 绑定同次构建的包内清单、资源、可执行文件和摘要。
func buildNative(ctx context.Context, p *project, out string) (_ launch.Development, err error) {
	m, err := authorManifest(p.dir)
	if err != nil {
		return launch.Development{}, err
	}
	if m.ID != p.manifest.ID || m.Role != p.manifest.Role || m.AdapterID != p.manifest.AdapterID {
		return launch.Development{}, fmt.Errorf("development component identity changed: %s", p.manifest.ID)
	}
	directory, err := os.MkdirTemp(out, p.manifest.ID+"-")
	if err != nil {
		return launch.Development{}, err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.RemoveAll(directory))
		}
	}()
	build, err := pluginkit.BuildDev(ctx, p.dir, directory)
	if err != nil {
		return launch.Development{}, err
	}
	if build.ID != m.ID || build.Role != m.Role || build.AdapterID != m.AdapterID {
		return launch.Development{}, fmt.Errorf("development component identity changed: %s", m.ID)
	}
	return builtDescription(build, p.dir)
}

// builtDescription 读取 pluginkit 为本次二进制发布的旁车资源。
func builtDescription(build pluginkit.Build, dir string) (launch.Development, error) {
	raw, err := pluginkit.ReadResources(build)
	if err != nil {
		return launch.Development{}, err
	}
	parsed, err := manifest.Parse(raw.Manifest)
	if err != nil {
		return launch.Development{}, err
	}
	if err := packages.CheckProtocol(parsed.Manifest); err != nil {
		return launch.Development{}, err
	}

	resources := componentresources.Resources{Manifest: raw.Manifest, ConfigSchema: raw.ConfigSchema, AdapterConfigSchema: raw.AdapterConfigSchema, I18n: raw.I18n}
	if parsed.Manifest.Pages != nil {
		resources.PageRoot = os.DirFS(filepath.Dir(build.Executable))
	}
	if err := validateResources(parsed, resources); err != nil {
		return launch.Development{}, err
	}
	return launch.Development{Manifest: parsed.Manifest, Binding: componentresources.Binding{Resources: resources},
		Executable: build.Executable, PackageDir: dir, Digest: build.Digest}, nil
}

// HasProjects 报告本次扫描是否选中了开发工程，包含纯静态 WebUI。
func (p *Projects) HasProjects() bool {
	return len(p.projects) != 0
}

// Startup 交回可以直接装配的组件描述和开发 WebUI 文件系统。
func (p *Projects) Startup() (components []launch.DevelopmentSource, webUIs []fs.FS) {
	for _, entry := range p.projects {
		if entry.assets != "" {
			webUIs = append(webUIs, os.DirFS(entry.assets))
		}
		if entry.native {
			components = append(components, func() (launch.Development, error) { return entry.initial, nil })
		}
	}
	return components, webUIs
}

// Close 在 Core 与轮询归还产物后移除本次开发目录。
func (p *Projects) Close() error {
	if p.output == "" {
		return nil
	}
	if err := os.RemoveAll(p.output); err != nil {
		return err
	}
	p.output = ""
	return nil
}
