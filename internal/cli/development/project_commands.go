package development

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/AlonaBot/AlonaBot/internal/core/build/generate"
	"github.com/AlonaBot/AlonaBot/internal/core/build/pluginkit"
)

// Check 只读检查组件工程或库应用引用的组件资源。
func Check(ctx context.Context, options generate.Options) error {
	component, err := hasAuthorManifest(options.Dir)
	if err != nil {
		return err
	}
	if component {
		return pluginkit.Check(ctx, options)
	}
	return pluginkit.CheckApp(ctx, options)
}

// Build 使用作者清单选择独立组件构建。库应用只返回可执行路径。
func Build(ctx context.Context, options generate.Options, out string) (pluginkit.Build, error) {
	component, err := hasAuthorManifest(options.Dir)
	if err != nil {
		return pluginkit.Build{}, err
	}
	if component {
		return pluginkit.Compile(ctx, options, out)
	}
	executable, err := pluginkit.CompileApp(ctx, options, out)
	return pluginkit.Build{Executable: executable}, err
}

// hasAuthorManifest 区分有作者清单的工程和需要扫描组件依赖的库入口。
func hasAuthorManifest(dir string) (bool, error) {
	_, err := os.Stat(filepath.Join(dir, "plugin.yaml"))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}
