package pluginkit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/AlonaBot/AlonaBot/internal/componentresources"
	"github.com/AlonaBot/AlonaBot/internal/generate"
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
	options, overlay, err := appOverlay(ctx, options, staging)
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
	if _, err := targetGoCommand(ctx, options, "build", "-buildvcs=false", "-overlay", overlay, "-o", temporary, "."); err != nil {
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
	_, _, err = appOverlay(ctx, options, staging)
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
func appOverlay(ctx context.Context, options generate.Options, staging string) (generate.Options, string, error) {
	options, err := moduleView(ctx, options, staging, true)
	if err != nil {
		return options, "", err
	}

	// 1. 由同一模块视图选择 SDK 与组件依赖，按入口合并资源。
	type listedPackage struct {
		Dir, Name, ImportPath string
		Imports               []string
	}
	raw, err := targetGoCommand(ctx, options, "list", "-json", ".")
	if err != nil {
		return options, "", err
	}
	var entry listedPackage
	if err := json.Unmarshal(raw, &entry); err != nil {
		return options, "", fmt.Errorf("decode application entry: %w", err)
	}
	if entry.Name != "main" || !slices.Contains(entry.Imports, embeddedPath) {
		return options, "", errors.New("directory must contain plugin.yaml or a main package importing " + embeddedPath)
	}
	virtual, err := resourceOverlay(ctx, options, staging)
	if err != nil {
		return options, "", err
	}
	listed, err := targetGoCommand(ctx, options, "list", "-deps", "-json", ".")
	if err != nil {
		return options, "", err
	}
	var bindings []componentresources.Binding
	decoder := json.NewDecoder(bytes.NewReader(listed))
	for {
		var pkg listedPackage
		if err := decoder.Decode(&pkg); err == io.EOF {
			break
		} else if err != nil {
			return options, "", fmt.Errorf("decode application dependencies: %w", err)
		}

		_, err := os.Stat(filepath.Join(pkg.Dir, projectFile))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return options, "", err
		}
		componentOptions := options
		componentOptions.Package = pkg.ImportPath
		result, err := generate.Scan(ctx, componentOptions)
		if err != nil {
			return options, "", fmt.Errorf("scan component %s: %w", pkg.ImportPath, err)
		}
		if len(result.Diagnostics) != 0 {
			var diagnostics []string
			for _, d := range result.Diagnostics {
				diagnostics = append(diagnostics, d.Pos+": "+d.Message)
			}
			return options, "", fmt.Errorf("scan component %s:\n%s", pkg.ImportPath, strings.Join(diagnostics, "\n"))
		}
		if result.Binding == nil {
			return options, "", fmt.Errorf("entry package %q has no component constructor", pkg.ImportPath)
		}
		bindings = append(bindings, *result.Binding)
	}

	// 2. 在临时目录生成资源 overlay，供检查和链接共用。
	replacements := make(map[string]string)
	if err := writeResourceOverlay(staging, virtual, bindings, "", replacements); err != nil {
		return options, "", err
	}
	overlay := filepath.Join(staging, "overlay.json")
	if err := writeBuildOverlay(overlay, replacements); err != nil {
		return options, "", err
	}
	return options, overlay, nil
}
