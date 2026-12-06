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
	// 1. 核对库应用入口，保留原模块视图的目标平台与 vendor 选择。
	dir, err := filepath.Abs(options.Dir)
	if err != nil {
		return "", err
	}
	dir, err = filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	options.Dir = dir
	options.BuildFlags = append(slices.Clone(options.BuildFlags), goFlags...)
	targetEnv, err := goCommand(ctx, options.Toolchain, dir, "env", "GOOS", "GOARCH")
	if err != nil {
		return "", err
	}
	target := strings.Fields(string(targetEnv))
	if options.GOOS == "" {
		options.GOOS = target[0]
	}
	if options.GOARCH == "" {
		options.GOARCH = target[1]
	}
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
	options, err = moduleView(ctx, options, staging, true)
	if err != nil {
		return "", err
	}

	// 2. 由同一模块视图选择 SDK 与组件依赖，按入口合并资源。
	type listedPackage struct {
		Dir, Name, ImportPath string
		Imports               []string
	}
	raw, err := targetGoCommand(ctx, options, "list", "-json", ".")
	if err != nil {
		return "", err
	}
	var entry listedPackage
	if err := json.Unmarshal(raw, &entry); err != nil {
		return "", fmt.Errorf("decode application entry: %w", err)
	}
	if entry.Name != "main" || !slices.Contains(entry.Imports, embeddedPath) {
		return "", errors.New("directory must contain plugin.yaml or a main package importing " + embeddedPath)
	}
	virtual, err := resourceOverlay(ctx, options, staging)
	if err != nil {
		return "", err
	}
	listed, err := targetGoCommand(ctx, options, "list", "-deps", "-json", ".")
	if err != nil {
		return "", err
	}
	var bindings []componentresources.Binding
	decoder := json.NewDecoder(bytes.NewReader(listed))
	for {
		var pkg listedPackage
		if err := decoder.Decode(&pkg); err == io.EOF {
			break
		} else if err != nil {
			return "", fmt.Errorf("decode application dependencies: %w", err)
		}

		_, err := os.Stat(filepath.Join(pkg.Dir, projectFile))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		componentOptions := options
		componentOptions.Package = pkg.ImportPath
		result, err := generate.Scan(ctx, componentOptions)
		if err != nil {
			return "", fmt.Errorf("scan component %s: %w", pkg.ImportPath, err)
		}
		if len(result.Diagnostics) != 0 {
			var diagnostics []string
			for _, d := range result.Diagnostics {
				diagnostics = append(diagnostics, d.Pos+": "+d.Message)
			}
			return "", fmt.Errorf("scan component %s:\n%s", pkg.ImportPath, strings.Join(diagnostics, "\n"))
		}
		if result.Binding == nil {
			return "", fmt.Errorf("entry package %q has no component constructor", pkg.ImportPath)
		}
		bindings = append(bindings, *result.Binding)
	}

	// 3. 只替换 SDK 的内部资源文件；构建成功后再发布产物。
	replacements := make(map[string]string)
	if err := writeResourceOverlay(staging, virtual, bindings, "", replacements); err != nil {
		return "", err
	}
	overlay := filepath.Join(staging, "overlay.json")
	if err := writeBuildOverlay(overlay, replacements); err != nil {
		return "", err
	}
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
