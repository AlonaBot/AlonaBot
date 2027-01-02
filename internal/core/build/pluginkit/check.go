package pluginkit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	"github.com/AlonaBot/AlonaBot/internal/core/build/generate"
	"github.com/AlonaBot/AlonaBot/internal/shared/releasenotes"
)

// Check 只读检查作者工程、入口和目标平台的资源。
func Check(ctx context.Context, options generate.Options) error {
	options.CGOEnabled = "0"
	options.RequireAdapterConstructor = true
	_, err := scanProject(ctx, options)
	return err
}

// CheckStaticWebUI 校验 WebUI 工程资源，并报告目标是否只有静态入口。
func CheckStaticWebUI(ctx context.Context, options generate.Options) (bool, error) {
	snapshot, err := readProject(ctx, options)
	if err != nil {
		return false, err
	}
	return snapshot.staticManifest != nil, nil
}

// projectScan 持有同一次校验所使用的作者 manifest、资源与资源绑定。
type projectScan struct {
	project        *manifest.Result
	generated      *generate.Result
	manifest       []byte
	staticManifest []byte // 静态 WebUI 的包内声明，在 Check 时完成与构建相同的校验。
	executable     map[string]bool
	files          map[string][]byte
}

// scanProject 校验工程资源，在临时模块视图中扫描进程入口。
func scanProject(ctx context.Context, options generate.Options) (_ *projectScan, err error) {
	snapshot, err := readProject(ctx, options)
	if err != nil || snapshot.staticManifest != nil {
		return snapshot, err
	}
	staging, err := os.MkdirTemp("", ".alonabot-check-*")
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(staging)) }()
	options, err = moduleView(ctx, options, staging, false)
	if err != nil {
		return nil, err
	}
	return snapshot, snapshot.scan(ctx, options)
}

// readProject 读取和校验作者工程的包资源；静态 WebUI 在此生成归档清单。
func readProject(ctx context.Context, options generate.Options) (*projectScan, error) {
	// 1. 解析作者 manifest，确定工程是否有可执行入口。
	raw, err := os.ReadFile(filepath.Join(options.Dir, projectFile))
	if err != nil {
		return nil, err
	}
	project, err := manifest.ParseProject(raw)
	if err != nil {
		return nil, fmt.Errorf("plugin.yaml:1:1: %w", err)
	}

	process := project.Manifest.Role != manifest.RoleWebUI
	if !process {
		process, err = webUIHasSource(ctx, options)
		if err != nil {
			return nil, err
		}
	}

	// 2. 收集与入口形态匹配的资源；静态 WebUI 另外生成独立包清单。
	executable := map[string]bool{}
	files, err := projectResources(options.Dir, project.Manifest, process, executable)
	if err != nil {
		return nil, err
	}

	snapshot := &projectScan{project: project, manifest: raw, files: files, executable: executable}
	if !process {
		snapshot.staticManifest, err = manifest.Generate(project.Manifest, manifest.BuildInfo{ManifestVersion: 1, OS: "any", Arch: "any"})
		if err != nil {
			return nil, err
		}
		return snapshot, nil
	}
	return snapshot, nil
}

// scan 收集组件绑定，并让归档资源采用同一次扫描的规范 Schema。
func (snapshot *projectScan) scan(ctx context.Context, options generate.Options) error {
	// 1. 把资源快照交给生成器，先返回扫描诊断或构造器缺失错误。
	files := snapshot.files
	options.Resources = maps.Clone(files)
	options.Resources[projectFile] = snapshot.manifest
	result, err := generate.Scan(ctx, options)
	if err != nil {
		return err
	}

	if len(result.Diagnostics) != 0 {
		diagnostics := make([]string, 0, len(result.Diagnostics))
		for _, d := range result.Diagnostics {
			diagnostics = append(diagnostics, d.Pos+": "+d.Message)
		}
		return errors.New(strings.Join(diagnostics, "\n"))
	}
	if result.Binding == nil {
		return errors.New("entry package must declare a component constructor")
	}

	// 2. 记录生成结果，包资源与生成代码均采用同一份规范 Schema。
	snapshot.generated = result
	if len(result.ConfigSchema) > 0 {
		files["plugin_config_schema.json"] = result.ConfigSchema
	}
	if raw, ok := files["adapter_config_schema.json"]; ok {
		schema, problems := configschema.Parse(raw)
		if len(problems) > 0 {
			return fmt.Errorf("adapter schema: %v", problems)
		}
		files["adapter_config_schema.json"] = schema.Canonical()
	}
	return nil
}

// webUIHasSource 使用目标工具链选文件；静态工程可以没有 Go module。
func webUIHasSource(ctx context.Context, options generate.Options) (bool, error) {
	var stderr bytes.Buffer
	cmd := options.Command(ctx, options.Dir, &stderr, "list", "-e", "-find", "-json", ".")
	cmd.Env = append(cmd.Env, "GO111MODULE=off")
	raw, err := cmd.Output()
	if err != nil {
		return false, fmt.Errorf("list WebUI source: %w", err)
	}
	var pkg struct {
		GoFiles, CgoFiles, InvalidGoFiles []string
		Error                             *struct{ Pos string }
	}
	if err := json.Unmarshal(raw, &pkg); err != nil {
		return false, fmt.Errorf("decode WebUI source list: %w", err)
	}
	// 选中的错误源码仍交给生成器诊断，不当成静态资源发布。
	return len(pkg.GoFiles)+len(pkg.CgoFiles)+len(pkg.InvalidGoFiles) != 0 || pkg.Error != nil && pkg.Error.Pos != "", nil
}

// resourceWalker 把各目录的普通文件读入同一份快照，跨目录检查路径冲突。
func resourceWalker(dir string, files map[string][]byte, executable map[string]bool) func(string) error {
	names := map[string]string{}

	// 1. 检查每个目录项，只保存普通文件。
	add := func(name string, info fs.FileInfo) error {
		if err := manifest.ValidateRelPath(name); err != nil {
			return err
		}
		if err := checkHardlink(filepath.Join(dir, filepath.FromSlash(name)), info); err != nil {
			return err
		}

		folded := strings.ToLower(name)
		if previous, ok := names[folded]; ok && previous != name {
			return fmt.Errorf("case-conflicting resource paths %q and %q", previous, name)
		}
		names[folded] = name

		if info.IsDir() {
			return nil
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("resource %q must be a regular file or directory", name)
		}

		raw, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
		if err != nil {
			return err
		}
		if info.Mode()&0o111 != 0 {
			executable[name] = true
		}
		files[name] = raw
		return nil
	}

	// 2. 遍历前逐级拒绝符号链接。
	return func(name string) error {
		if err := manifest.ValidateRelPath(name); err != nil {
			return err
		}

		for parent := name; parent != "."; parent = filepath.ToSlash(filepath.Dir(parent)) {
			info, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(parent)))
			if err != nil {
				return err
			}
			if info.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("resource path %q contains a symbolic link", name)
			}
		}

		return filepath.Walk(filepath.Join(dir, filepath.FromSlash(name)), func(path string, info fs.FileInfo, err error) error {
			if err != nil {
				return err
			}
			relative, err := filepath.Rel(dir, path)
			if err != nil {
				return err
			}
			return add(filepath.ToSlash(relative), info)
		})
	}
}

// collectPages 收录整个页面目录，并核对清单声明的入口和图标。
func collectPages(pages *manifest.Pages, walk func(string) error, files map[string][]byte) error {
	if pages == nil {
		return nil
	}
	if err := walk(pages.Dir); err != nil {
		return err
	}
	for _, file := range pages.Files() {
		if _, ok := files[file]; !ok {
			return fmt.Errorf("page file %q is missing", file)
		}
	}
	return nil
}

// collectSkills 只允许省略约定目录，显式声明的目录必须存在。
func collectSkills(dir, name string, walk func(string) error) error {
	explicit := name != ""
	if !explicit {
		name = manifest.DefaultSkillsDirectory
	}
	info, err := os.Lstat(filepath.Join(dir, name))
	if !explicit && errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("skills path %q must be a directory", name)
	}
	return walk(name)
}

// projectResources 在工程文件系统边界检查打包资源，所有角色共用这份白名单。
func projectResources(dir string, project *manifest.Manifest, process bool, executable map[string]bool) (map[string][]byte, error) {
	// 1. 收录扩展页面和静态 WebUI。
	files := map[string][]byte{}
	walk := resourceWalker(dir, files, executable)
	if err := collectPages(project.Pages, walk, files); err != nil {
		return nil, err
	}
	if project.Role == manifest.RoleWebUI {
		if err := walk(project.Assets); err != nil {
			return nil, err
		}
		if _, ok := files[project.Assets+"/index.html"]; !ok {
			return nil, fmt.Errorf("%s/index.html is missing", project.Assets)
		}
	}

	// 2. 收录进程组件的配置 Schema、翻译和随包文件。
	if process {
		if project.Role == manifest.RoleAdapter {
			if _, err := os.Stat(filepath.Join(dir, "adapter_config_schema.json")); err != nil {
				return nil, fmt.Errorf("adapter_config_schema.json:1:1: %w", err)
			}
		}

		resources := []string{"plugin_config_schema.json", "adapter_config_schema.json", "i18n"}
		if project.Role != manifest.RoleWebUI {
			if err := collectSkills(dir, project.Skills, walk); err != nil {
				return nil, err
			}
			resources = append(resources, "assets")
		}
		for _, name := range resources {
			if _, err := os.Lstat(filepath.Join(dir, name)); errors.Is(err, os.ErrNotExist) {
				continue
			} else if err != nil {
				return nil, err
			}
			if err := walk(name); err != nil {
				return nil, err
			}

			if name == "i18n" {
				if _, ok := files["i18n/en-US.json"]; !ok {
					return nil, errors.New("i18n/en-US.json: source catalog is missing")
				}
			}
		}
	}

	// 3. 核对目标版本的发行说明，再收录发行资源。
	if err := releasenotes.CheckPackage(dir, project.Version); err != nil {
		return nil, err
	}

	for _, name := range []string{"LICENSE", manifest.ChangelogFile, manifest.ChangelogDirectory} {
		if _, err := os.Lstat(filepath.Join(dir, name)); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return nil, err
		}
		if err := walk(name); err != nil {
			return nil, err
		}
	}

	// 4. 读取 Schema 引用的示例图片并核对内容类型，最后收录 manifest 声明的图标。
	for _, schemaName := range []string{"plugin_config_schema.json", "adapter_config_schema.json"} {
		raw, exists := files[schemaName]
		if !exists {
			continue
		}
		schema, problems := configschema.Parse(raw)
		if len(problems) != 0 {
			return nil, fmt.Errorf("%s: %v", schemaName, problems)
		}

		for _, name := range schema.ExampleImages() {
			if err := walk(name); err != nil {
				return nil, fmt.Errorf("%s:%s: %w", schemaName, configschema.ExampleImageLocation(raw, name), err)
			}

			content, exists := files[name]
			if !exists {
				return nil, fmt.Errorf("%s:%s: image %q must be a regular file", schemaName, configschema.ExampleImageLocation(raw, name), name)
			}
			if expected := configschema.ExampleContentType(name); http.DetectContentType(content) != expected {
				return nil, fmt.Errorf("%s:%s: image %q content does not match its extension", schemaName, configschema.ExampleImageLocation(raw, name), name)
			}
		}
	}

	if project.Icon != "" {
		if err := walk(project.Icon); err != nil {
			return nil, err
		}
		if _, ok := files[project.Icon]; !ok {
			return nil, fmt.Errorf("icon %q must be a regular file", project.Icon)
		}
	}
	return files, nil
}
