package pluginkit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/AlonaBot/AlonaBot/internal/core/build/generate"
	"github.com/AlonaBot/AlonaBot/internal/shared/componentresources"
)

// CompileApp 扫描库应用的组件依赖，在所选 SDK 的内部包中链接资源并发布应用。
// goFlags 仅供仓库测试传入 Go 构建选项，CLI 不暴露。
func CompileApp(ctx context.Context, options generate.Options, outDir string, goFlags ...string) (executable string, err error) {
	// 1. 固定工程路径与目标，再准备本次构建的临时目录。
	options.BuildFlags = append(slices.Clone(options.BuildFlags), goFlags...)
	options, err = appTarget(ctx, options)
	if err != nil {
		return "", err
	}
	dir := options.Dir
	if outDir == "" {
		outDir = filepath.Join(dir, "bin")
	}
	outDir, err = filepath.Abs(outDir)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(outDir, privateMode); err != nil {
		return "", err
	}
	staging, err := os.MkdirTemp(outDir, ".alonabot-app-*")
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(staging)) }()
	options, err = appOverlay(ctx, options, staging)
	if err != nil {
		return "", err
	}

	// 2. 只在链接成功后发布应用。
	name := filepath.Base(dir)
	if options.GOOS == "windows" {
		name += ".exe"
	}
	executable = filepath.Join(outDir, name)
	temporary := filepath.Join(staging, name)
	if _, err := targetGoCommand(ctx, options, "build", "-buildvcs=false", "-o", temporary, "."); err != nil {
		return "", err
	}
	if err := os.Rename(temporary, executable); err != nil {
		return "", fmt.Errorf("publish application executable: %w", err)
	}
	return executable, nil
}

// CheckApp 用与 CompileApp 一致的目标与资源扫描检查库应用，临时文件留在系统临时目录。
func CheckApp(ctx context.Context, options generate.Options) (err error) {
	options, err = appTarget(ctx, options)
	if err != nil {
		return err
	}
	staging, err := os.MkdirTemp("", ".alonabot-app-check-*")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(staging)) }()
	_, err = appOverlay(ctx, options, staging)
	return err
}

// appTarget 解析库应用的真实工程目录和 Go 工具链目标。
func appTarget(ctx context.Context, options generate.Options) (generate.Options, error) {
	dir, err := filepath.Abs(options.Dir)
	if err != nil {
		return options, err
	}
	dir, err = filepath.EvalSymlinks(dir)
	if err != nil {
		return options, err
	}
	options.Dir = dir
	targetEnv, err := goCommand(ctx, options.Toolchain, dir, "env", "GOOS", "GOARCH")
	if err != nil {
		return options, err
	}
	target := strings.Fields(string(targetEnv))
	if options.GOOS == "" {
		options.GOOS = target[0]
	}
	if options.GOARCH == "" {
		options.GOARCH = target[1]
	}
	return options, nil
}

// appOverlay 扫描库应用引用的组件并生成绑定资源，返回同一模块视图中的构建选项。
func appOverlay(ctx context.Context, options generate.Options, staging string) (generate.Options, error) {
	options, err := moduleView(ctx, options, staging, true)
	if err != nil {
		return options, err
	}

	// 1. 由同一模块视图选择 SDK 与组件依赖，按入口合并资源。
	type listedPackage struct {
		Dir, Name, ImportPath string
		Imports               []string
	}
	raw, err := targetGoCommand(ctx, options, "list", "-json", ".")
	if err != nil {
		return options, err
	}
	var entry listedPackage
	if err := json.Unmarshal(raw, &entry); err != nil {
		return options, fmt.Errorf("decode application entry: %w", err)
	}
	if entry.Name != "main" || !slices.Contains(entry.Imports, embeddedPath) {
		return options, errors.New("directory must contain plugin.yaml or a main package importing " + embeddedPath)
	}
	listed, err := targetGoCommand(ctx, options, "list", "-deps", "-json", ".")
	if err != nil {
		return options, err
	}
	virtual, err := resourceOverlay(ctx, options, staging)
	if err != nil {
		return options, err
	}
	var bindings []componentresources.Binding
	var resourcePath string
	files := make(map[string]generate.EmbeddedFiles)
	decoder := json.NewDecoder(bytes.NewReader(listed))
	for {
		var pkg listedPackage
		if err := decoder.Decode(&pkg); err == io.EOF {
			break
		} else if err != nil {
			return options, fmt.Errorf("decode application dependencies: %w", err)
		}

		if pkg.ImportPath == resourcePackage || pkg.ImportPath == priorResourcePackage {
			resourcePath = pkg.ImportPath
		}
		_, err := os.Stat(filepath.Join(pkg.Dir, projectFile))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return options, err
		}
		componentOptions := options
		componentOptions.Package = pkg.ImportPath
		result, err := generate.Scan(ctx, componentOptions)
		if err != nil {
			return options, fmt.Errorf("scan component %s: %w", pkg.ImportPath, err)
		}
		if len(result.Diagnostics) != 0 {
			var diagnostics []string
			for _, d := range result.Diagnostics {
				diagnostics = append(diagnostics, d.Pos+": "+d.Message)
			}
			return options, fmt.Errorf("scan component %s:\n%s", pkg.ImportPath, strings.Join(diagnostics, "\n"))
		}
		if result.Binding == nil {
			return options, fmt.Errorf("entry package %q has no component constructor", pkg.ImportPath)
		}
		static, err := stageAppFiles(pkg.Dir, staging, filepath.Dir(virtual), len(bindings), result, options.SourceOverlay)
		if err != nil {
			return options, fmt.Errorf("stage component %s: %w", pkg.ImportPath, err)
		}
		if len(static.Paths) > 0 {
			files[result.Binding.Entry] = static
		}
		bindings = append(bindings, *result.Binding)
	}

	// 2. 在临时目录生成资源 overlay，供检查和链接共用。
	if err := writeResourceOverlay(staging, virtual, bindings, "", files, options.SourceOverlay); err != nil {
		return options, err
	}
	if err := writeBuildOverlay(filepath.Join(staging, overlayFile), options.SourceOverlay); err != nil {
		return options, err
	}
	// 仅静态文件需要新版宿主。让所选工具链在 check 时也校验嵌入路径与 SDK 绑定接口。
	if len(files) > 0 {
		if _, err := targetGoCommand(ctx, options, "list", "-export", resourcePath); err != nil {
			return options, fmt.Errorf("compile embedded assets and pages with the selected SDK (upgrade the SDK if WithEmbeddedFiles is missing): %w", err)
		}
	}
	return options, nil
}

// stageAppFiles 只把校验过的静态文件快照映射到 SDK 的虚拟子目录，避免链接时重新读取作者目录。
func stageAppFiles(dir, staging, virtual string, index int, result *generate.Result, overlay generate.Overlay) (generate.EmbeddedFiles, error) {
	// 1. 与独立包共用路径和文件类型检查，页面目录保留工程相对路径。
	var static generate.EmbeddedFiles
	files := make(map[string][]byte)
	executable := map[string]bool{}
	walk := resourceWalker(dir, files, executable)
	if err := collectPages(result.Pages, walk, files); err != nil {
		return static, err
	}
	if err := collectSkills(dir, result.Skills, walk); err != nil {
		return static, err
	}
	if result.Binding.Resources.Assets != nil {
		if err := walk(componentresources.AssetsDirectory); err != nil {
			return static, err
		}
	}

	// 2. 每个入口使用独立前缀，暂存文件只用序号命名。
	static.Root = fmt.Sprintf("_alonabot_%d", index)
	static.Executable = slices.Sorted(maps.Keys(executable))
	static.Paths = slices.Sorted(maps.Keys(files))
	for i, name := range static.Paths {
		path := filepath.Join(staging, fmt.Sprintf("%s_%d", static.Root, i))
		if err := os.WriteFile(path, files[name], fileMode); err != nil {
			return static, err
		}
		overlay[filepath.Join(virtual, static.Root, filepath.FromSlash(name))] = path
	}
	return static, nil
}
