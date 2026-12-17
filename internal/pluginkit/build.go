// Package pluginkit 创建、检查、构建和打包组件工程，复用 SDK 生成器与 Go 工具链。
//
// BuildDev 通过 overlay 注入资源与薄入口，保留作者目录原样；构建成功后才替换可执行文件。
// 组件运行与热部署由调用方装配。
//
// 包的组成：[Init] 创建作者工程，[Check] 只读检查，[Compile] 发布正式构建；
// [BuildDev] 提供只读开发构建，[Pack] 输出归档与发布清单。
package pluginkit

import (
	"bytes"
	"context"
	"crypto/sha512"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	"github.com/AlonaBot/AlonaBot/internal/componentresources"
	"github.com/AlonaBot/AlonaBot/internal/generate"
)

const (
	// projectFile 指定工程根目录下供构建和打包共用的组件清单。
	projectFile = "plugin.yaml"
	// entryFile 指定开发入口在 Go overlay 中呈现的虚拟源文件名。
	entryFile = "alonabot_main.go"
	// entryDir 保存开发构建自动生成的入口，避免把它写入组件源码目录。
	entryDir = ".alonabot-dev"
	// sdkPath 指定入口分析识别的官方 SDK 导入路径，而不是本地包别名。
	sdkPath = "github.com/AlonaBot/AlonaBot/sdk"
	// privateMode 限制开发构建临时目录仅可由当前用户访问。
	privateMode = 0o700
	// fileMode 限制生成的入口和 overlay 配置仅可由当前用户读写。
	fileMode = 0o600
)

// Build 保存可执行文件、工程 manifest 原文与组件身份。
type Build struct {
	Executable      string
	Manifest        []byte
	PackageManifest []byte // 包内构建元数据，与旁车资源同源。
	Digest          []byte // 与独立进程 Hello 绑定的可执行文件摘要。
	Role            manifest.Role
	ID, AdapterID   string
}

// BuildDev 构建 dir 中的组件到 outDir，失败时保留编译器原文与上一次成功的产物。
func BuildDev(ctx context.Context, dir, outDir string) (Build, error) {
	return buildComponent(ctx, generate.Options{Dir: dir}, outDir, true, nil)
}

// Compile 生成目标资源并发布独立组件与包内 manifest；outDir 为空时使用工程 bin/。
func Compile(ctx context.Context, options generate.Options, outDir string) (Build, error) {
	return buildComponent(ctx, options, outDir, false, nil)
}

// buildComponent 扫描与链接同一目标，成功后发布可执行文件和本次资源。
func buildComponent(ctx context.Context, options generate.Options, outDir string, development bool, snapshot *projectScan) (build Build, err error) {
	dir := options.Dir

	// 1. 身份与生成诊断先于产物发布；开发构建保持工程目录只读。
	dir, err = filepath.Abs(dir)
	if err != nil {
		return build, err
	}
	dir, err = filepath.EvalSymlinks(dir)
	if err != nil {
		return build, err
	}
	options.Dir = dir
	if development {
		options.GOOS = runtime.GOOS
		options.GOARCH = runtime.GOARCH
	} else {
		options.CGOEnabled = "0"
		options.RequireAdapterConstructor = true
	}
	targetEnv, err := goCommand(ctx, options.Toolchain, dir, "env", "GOOS", "GOARCH")
	if err != nil {
		return build, err
	}
	targetParts := strings.Fields(string(targetEnv))
	if options.GOOS == "" {
		options.GOOS = targetParts[0]
	}
	if options.GOARCH == "" {
		options.GOARCH = targetParts[1]
	}
	if snapshot == nil {
		snapshot, err = readProject(ctx, options)
		if err != nil {
			return build, err
		}
	}
	project := snapshot.project
	build.Manifest = snapshot.manifest
	build.Role, build.ID, build.AdapterID = project.Manifest.Role, project.Manifest.ID, project.Manifest.AdapterID
	if outDir == "" {
		outDir = filepath.Join(dir, "bin")
	}
	outDir, err = filepath.Abs(outDir)
	if err != nil {
		return build, err
	}
	outputProject := filepath.Join(outDir, projectFile)
	if info, statErr := os.Stat(outputProject); statErr == nil {
		author, statErr := os.Stat(filepath.Join(dir, projectFile))
		if statErr != nil {
			return build, statErr
		}
		if !development && os.SameFile(info, author) {
			return build, errors.New("output directory would overwrite the author manifest")
		}
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return build, statErr
	}
	if snapshot.staticManifest != nil {
		if development {
			return build, errors.New("webui projects have no development executable")
		}
		build.PackageManifest = snapshot.staticManifest
		if err = os.MkdirAll(outDir, privateMode); err != nil {
			return build, err
		}
		if err = writeProjectResources(outDir, snapshot.files); err != nil {
			return build, err
		}
		err = os.WriteFile(filepath.Join(outDir, projectFile), build.PackageManifest, fileMode)
		return build, err
	}

	// 2. 在临时模块视图解析目标依赖，再定位最终选中的 SDK 并扫描资源。
	if err := os.MkdirAll(outDir, privateMode); err != nil {
		return build, err
	}
	staging, err := os.MkdirTemp(filepath.Dir(outDir), ".alonabot-build-*")
	if err != nil {
		return build, err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(staging)) }()
	prepared, err := prepareComponentBuild(ctx, options, staging, development, snapshot)
	if err != nil {
		return build, err
	}
	options = prepared.options
	result := snapshot.generated

	// 3. 链接到临时路径，避免编译失败或运行中的旧二进制受到写入影响。
	name := build.ID
	if !development {
		name = "component"
	}
	if options.GOOS == "windows" {
		name += ".exe"
	}
	protocol, err := linkedSDKProtocol(ctx, options, prepared.target, result.HTTP)
	if err != nil {
		return build, err
	}
	build.PackageManifest, err = manifest.Generate(project.Manifest, manifest.BuildInfo{
		ManifestVersion: 1, ProtocolMinMajor: &protocol.major, ProtocolMaxMajor: &protocol.major,
		RequiredCapabilities: &protocol.required, OS: options.GOOS, Arch: options.GOARCH,
		Entrypoint: name, MigrationMode: manifest.MigrationMode(prepared.migrationMode), PrepareEffects: manifest.PrepareEffects(prepared.prepareEffects),
	})
	if err != nil {
		return build, err
	}
	resources := Resources{Manifest: build.PackageManifest, ConfigSchema: result.ConfigSchema, I18n: map[string][]byte{}}
	resources.AdapterConfigSchema = snapshot.files["adapter_config_schema.json"]
	for name, raw := range snapshot.files {
		if strings.HasPrefix(name, "i18n/") && filepath.Dir(name) == "i18n" && strings.HasSuffix(name, ".json") {
			resources.I18n[filepath.Base(name)] = raw
		}
	}
	metadata, err := json.Marshal(resources)
	if err != nil {
		return build, err
	}
	metadataPath := filepath.Join(staging, "resources.json")
	if err := os.WriteFile(metadataPath, metadata, fileMode); err != nil {
		return build, err
	}
	executable := filepath.Join(staging, name)
	if _, err := targetGoCommand(ctx, options, "build", "-trimpath", "-buildvcs=false", "-o", executable, prepared.target); err != nil {
		return build, err
	}

	// 4. 正式构建写入包清单，WebUI 同时写入项目资源。最后发布摘要资源和入口。
	if !development {
		if build.Role == manifest.RoleWebUI {
			if err := writeProjectResources(outDir, snapshot.files); err != nil {
				return build, err
			}
		}
		if err := os.WriteFile(filepath.Join(outDir, projectFile), build.PackageManifest, fileMode); err != nil {
			return build, err
		}
	}
	build.Executable = filepath.Join(outDir, name)
	err = publishComponentExecutable(&build, executable, metadataPath)
	return build, err
}

// publishComponentExecutable 保存与二进制摘要对应的资源，再发布已编译的入口。
// build.Executable 由调用者设定；读取入口成功后更新 build.Digest，即使后续发布失败也保留该摘要。
func publishComponentExecutable(build *Build, executable, metadataPath string) error {
	content, err := os.ReadFile(executable)
	if err != nil {
		return err
	}
	digest := sha512.Sum512_256(content)
	build.Digest = digest[:]
	// 资源按摘要保存，旧进程使用的资源在新构建发布期间仍然可读。
	if err := os.Rename(metadataPath, fmt.Sprintf("%s.%x.json", build.Executable, build.Digest)); err != nil {
		return err
	}
	if err := os.Rename(executable, build.Executable); err != nil {
		return fmt.Errorf("publish development executable: %w", err)
	}
	return nil
}

// componentBuildInputs 保存链接组件及生成包清单所需的临时构建输入。
type componentBuildInputs struct {
	options        generate.Options
	target         string
	migrationMode  string
	prepareEffects string
}

// prepareComponentBuild 准备依赖、资源与入口覆盖项，由调用者负责清理 staging。
func prepareComponentBuild(ctx context.Context, options generate.Options, staging string, development bool, snapshot *projectScan) (componentBuildInputs, error) {
	// 1. 在临时模块视图解析目标依赖，再扫描当前 SDK 对应的资源。
	directory := options.Dir
	options, err := moduleView(ctx, options, staging, false)
	if err != nil {
		return componentBuildInputs{}, err
	}
	if _, err := targetGoCommand(ctx, options, "list", "-deps", ".", sdkPath); err != nil {
		return componentBuildInputs{}, err
	}
	virtual, err := resourceOverlay(ctx, options, staging)
	if err != nil {
		return componentBuildInputs{}, err
	}
	if err := snapshot.scan(ctx, options); err != nil {
		return componentBuildInputs{}, err
	}
	result := snapshot.generated
	binding := *result.Binding

	// 2. 按目标入口包和迁移声明生成构建 overlay。
	var entry struct {
		Name, ImportPath string
		GoFiles          []string
	}
	listed, err := targetGoCommand(ctx, options, "list", "-json", ".")
	if err != nil {
		return componentBuildInputs{}, err
	}
	if err := json.Unmarshal(listed, &entry); err != nil {
		return componentBuildInputs{}, fmt.Errorf("decode entry package: %w", err)
	}
	mode, effects, err := migrationMode(ctx, options, development)
	if err != nil {
		return componentBuildInputs{}, err
	}
	target, err := overlayEntrypoint(directory, staging, entry.Name, entry.ImportPath, entry.GoFiles, snapshot.project.Manifest.Role, options.SourceOverlay)
	if err != nil {
		return componentBuildInputs{}, err
	}

	// 3. 汇总入口与资源覆盖项，供后续 go build 读取。
	if err := writeResourceOverlay(staging, virtual, []componentresources.Binding{binding}, binding.Entry, options.SourceOverlay); err != nil {
		return componentBuildInputs{}, err
	}
	if err := writeBuildOverlay(filepath.Join(staging, overlayFile), options.SourceOverlay); err != nil {
		return componentBuildInputs{}, err
	}

	return componentBuildInputs{options: options, target: target, migrationMode: mode, prepareEffects: effects}, nil
}

// overlayEntrypoint 按角色选择 SDK 启动包，并为缺少 main 的工程生成进程入口。
// 非 main 包通过导入路径调用组件的 New；自带 main 时不覆盖作者的启动逻辑。
// 生成物写在暂存目录中，只有写入成功才更新 overlay，不修改工程源文件。
func overlayEntrypoint(dir, staging, entryName, importPath string, files []string, role manifest.Role, overlay generate.Overlay) (string, error) {
	write := func(virtual string, source string) error {
		path := filepath.Join(staging, entryFile)
		if err := os.WriteFile(path, []byte(source), fileMode); err != nil {
			return err
		}
		overlay[virtual] = path
		return nil
	}

	// 两类组件都有 Run，但只有适配器入口能从返回值推导账号实例类型。
	entrySDK := sdkPath
	if role == manifest.RoleAdapter {
		entrySDK += "/adapter"
	}

	if entryName != "main" {
		source := fmt.Sprintf("package main\nimport (\"log/slog\"; \"os\"; sdk %q; component %q)\nfunc main() { if err := sdk.Run(component.New()); err != nil { slog.Error(\"component stopped\", \"error\", err); os.Exit(1) } }\n", entrySDK, importPath)
		if err := write(filepath.Join(dir, entryDir, entryFile), source); err != nil {
			return "", err
		}
		return "./" + entryDir, nil
	}

	hasMain, err := declaresMain(dir, files, overlay)
	if err != nil {
		return "", err
	}
	if !hasMain {
		source := fmt.Sprintf("package main\nimport (\"log/slog\"; \"os\"; sdk %q)\nfunc main() { if err := sdk.Run(New()); err != nil { slog.Error(\"component stopped\", \"error\", err); os.Exit(1) } }\n", entrySDK)
		if err := write(filepath.Join(dir, entryFile), source); err != nil {
			return "", err
		}
	}
	return ".", nil
}

// writeProjectResources 保持相对路径发布随包资源。
func writeProjectResources(dir string, files map[string][]byte) error {
	for name, raw := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), privateMode); err != nil {
			return err
		}
		if err := os.WriteFile(path, raw, fileMode); err != nil {
			return err
		}
	}
	return nil
}

// migrationMode 检查参与构建的本 module 中的 SDK 函数引用，包含别名和传参。
func migrationMode(ctx context.Context, options generate.Options, development bool) (string, string, error) {
	// 1. 根据目标构建环境枚举依赖与当前模块源码。
	listed, err := targetGoCommand(ctx, options, "list", "-deps", "-json", ".")
	if err != nil {
		return "", "", err
	}

	// 2. 按依赖条目检查独立组件的导入边，并从本模块的数据库引用推导迁移声明。
	decoder := json.NewDecoder(bytes.NewReader(listed))
	mode, effects := manifest.MigrationNone, manifest.EffectsNone
	var self, versioned bool
	for {
		var pkg struct {
			ImportPath string
			Dir        string
			GoFiles    []string
			Module     *struct{ Main bool }
		}
		if err := decoder.Decode(&pkg); err == io.EOF {
			break
		} else if err != nil {
			return "", "", err
		}

		if !development && (pkg.ImportPath == embeddedPath || strings.HasPrefix(pkg.ImportPath, modulePath+"/internal/core/")) {
			return "", "", fmt.Errorf("independent component imports Core package %q", pkg.ImportPath)
		}
		if pkg.ImportPath == sdkPath+"/kv" {
			effects = manifest.EffectsManagedDB
		}
		if pkg.Module == nil || !pkg.Module.Main {
			continue
		}

		for _, name := range pkg.GoFiles {
			file, err := parseBuildFile(token.NewFileSet(), filepath.Join(pkg.Dir, name), options.SourceOverlay)
			if err != nil {
				return "", "", err
			}

			aliases := map[string]bool{}
			for _, imported := range file.Imports {
				path, err := strconv.Unquote(imported.Path.Value)
				if err != nil {
					return "", "", err
				}
				if path == sdkPath+"/sqlitedb" || path == sdkPath+"/gormdb" {
					alias := filepath.Base(path)
					if imported.Name != nil {
						alias = imported.Name.Name
					}
					aliases[alias] = true
				}
			}

			ast.Inspect(file, func(node ast.Node) bool {
				var name string
				switch fun := node.(type) {
				case *ast.SelectorExpr:
					if owner, ok := fun.X.(*ast.Ident); ok && aliases[owner.Name] {
						name = fun.Sel.Name
					}
				case *ast.Ident:
					if aliases["."] {
						name = fun.Name
					}
				}
				switch name {
				case "Migrate":
					self = true
					mode, effects = manifest.MigrationSelf, manifest.EffectsManagedDB
				case "Migrations":
					versioned = true
					mode, effects = manifest.MigrationVersioned, manifest.EffectsManagedDB
				case "Open":
					effects = manifest.EffectsManagedDB
				}
				return true
			})
		}
	}

	// 3. 扫描完成后拒绝同时声明两种迁移模式的组件。
	if self && versioned {
		return "", "", errors.New("registrations for Migrate and Migrations are mutually exclusive")
	}
	return string(mode), string(effects), nil
}

// goCommand 执行不接受构建选项的工具链子命令并保留诊断。
func goCommand(ctx context.Context, toolchain generate.Toolchain, dir string, args ...string) ([]byte, error) {
	var stderr bytes.Buffer
	output, err := toolchain.Output(ctx, toolchain.Command(ctx, dir, &stderr, args...), &stderr)
	if err != nil {
		return output, fmt.Errorf("go %s: %w\n%s%s", strings.Join(args, " "), err, output, stderr.String())
	}
	return output, nil
}

// declaresMain 判断入口包是否已由作者声明 main。
func declaresMain(dir string, files []string, overlay generate.Overlay) (bool, error) {
	for _, name := range files {
		file, err := parseBuildFile(token.NewFileSet(), filepath.Join(dir, name), overlay)
		if err != nil {
			return false, err
		}
		for _, declaration := range file.Decls {
			if function, ok := declaration.(*ast.FuncDecl); ok && function.Recv == nil && function.Name.Name == "main" {
				return true, nil
			}
		}
	}
	return false, nil
}

// parseBuildFile 解析 Go 实际选用的源码，以虚拟路径报告语法错误。
func parseBuildFile(files *token.FileSet, path string, overlay generate.Overlay) (*ast.File, error) {
	source, err := overlay.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return parser.ParseFile(files, path, source, 0)
}

// targetGoCommand 执行指定目标和模块视图下的 Go 构建命令。
func targetGoCommand(ctx context.Context, options generate.Options, action string, args ...string) ([]byte, error) {
	var stderr bytes.Buffer
	command := options.Command(ctx, options.Dir, &stderr, action, args...)
	output, err := options.Toolchain.Output(ctx, command, &stderr)
	if err != nil {
		return output, fmt.Errorf("go %s %s: %w\n%s%s", action, strings.Join(args, " "), err, output, stderr.String())
	}
	return output, nil
}
