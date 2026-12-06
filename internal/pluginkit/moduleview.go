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

const (
	resourcePackage = modulePath + "/internal/componentresources"
	resourceFile    = "lookup.go"
)

// moduleView 隔离 Go 对模块配置的写入；应用构建沿用调用方的 vendor 选择。
func moduleView(ctx context.Context, options generate.Options, staging string, app bool) (generate.Options, error) {
	raw, err := goCommand(ctx, options.Toolchain, options.Dir, "env", "-json", "GOMOD", "GOWORK")
	if err != nil {
		return options, err
	}
	var env struct{ GOMOD, GOWORK string }
	if err := json.Unmarshal(raw, &env); err != nil {
		return options, fmt.Errorf("decode Go module environment: %w", err)
	}

	if env.GOWORK != "" && env.GOWORK != "off" {
		options.WorkFile, err = stageWorkspace(ctx, options, env.GOWORK, staging)
		return options, err
	}
	if env.GOMOD == "" || env.GOMOD == os.DevNull {
		return options, errors.New("component build requires a Go module")
	}
	options.ModFile = filepath.Join(staging, "project.mod")
	if !app {
		options.ModMode = "mod"
	}
	return options, copyModuleFiles(env.GOMOD, options.ModFile, ".mod")
}

// copyModuleFiles 复制模块配置和已有的配对校验文件。
func copyModuleFiles(from, to, suffix string) error {
	for _, pair := range [][2]string{{from, to}, {strings.TrimSuffix(from, suffix) + ".sum", strings.TrimSuffix(to, suffix) + ".sum"}} {
		raw, err := os.ReadFile(pair[0])
		if errors.Is(err, os.ErrNotExist) && pair[0] != from {
			continue
		}
		if err != nil {
			return fmt.Errorf("read module configuration: %w", err)
		}
		if err := os.WriteFile(pair[1], raw, fileMode); err != nil {
			return fmt.Errorf("stage module configuration: %w", err)
		}
	}
	return nil
}

type moduleVersion struct{ Path, Version string }

// spec 返回 go work edit 使用的模块标识。
func (m moduleVersion) spec() string {
	if m.Version != "" {
		return m.Path + "@" + m.Version
	}
	return m.Path
}

// stageWorkspace 在复制的工作区中转换相对 use 与 replace，维持原源码选择。
func stageWorkspace(ctx context.Context, options generate.Options, original, staging string) (string, error) {
	// 1. 读取 Go 已解析的工作区，把相对路径定位到原目录。
	path := filepath.Join(staging, "go.work")
	if err := copyModuleFiles(original, path, ""); err != nil {
		return "", err
	}
	raw, err := goCommand(ctx, options.Toolchain, options.Dir, "work", "edit", "-json", original)
	if err != nil {
		return "", err
	}
	var workspace struct {
		Use     []struct{ DiskPath string }
		Replace []struct{ Old, New moduleVersion }
	}
	if err := json.Unmarshal(raw, &workspace); err != nil {
		return "", fmt.Errorf("decode Go workspace: %w", err)
	}

	root := filepath.Dir(original)
	args := []string{"work", "edit"}
	for _, use := range workspace.Use {
		directory := use.DiskPath
		if !filepath.IsAbs(directory) {
			directory = filepath.Join(root, directory)
		}
		// CLI 以真实路径为构建目录；Go 用路径比较工作区中的主模块。
		directory, err := filepath.EvalSymlinks(directory)
		if err != nil {
			return "", fmt.Errorf("resolve workspace module %s: %w", use.DiskPath, err)
		}
		if directory != use.DiskPath {
			args = append(args, "-dropuse="+use.DiskPath, "-use="+directory)
		}
	}
	workReplacements := make(map[string]bool)
	for _, replacement := range workspace.Replace {
		old := replacement.Old.spec()
		workReplacements[old] = true
		if replacement.New.Version == "" && !filepath.IsAbs(replacement.New.Path) {
			args = append(args, "-replace="+old+"="+filepath.Join(root, replacement.New.Path))
		}
	}
	args = append(args, path)
	if _, err := goCommand(ctx, options.Toolchain, options.Dir, args...); err != nil {
		return "", err
	}

	// 2. Go 从工作区目录选择 vendor；同时重定位它记录的相对替换路径。
	if err := stageWorkspaceVendor(root, staging, workReplacements); err != nil {
		return "", err
	}
	return path, nil
}

// stageWorkspaceVendor 保留工作区的 vendored 包与模块一致性校验。
func stageWorkspaceVendor(root, staging string, workReplacements map[string]bool) error {
	source := filepath.Join(root, "vendor")
	if _, err := os.Stat(source); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	destination := filepath.Join(staging, "vendor")
	if err := os.CopyFS(destination, os.DirFS(source)); err != nil {
		return fmt.Errorf("stage workspace vendor: %w", err)
	}
	path := filepath.Join(destination, "modules.txt")
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	lines := strings.Split(string(raw), "\n")
	for i, line := range lines {
		module, replacement, found := strings.Cut(line, " => ")
		relative := replacement == "." || replacement == ".." || strings.HasPrefix(replacement, "./") || strings.HasPrefix(replacement, "../")
		if !found || !strings.HasPrefix(module, "# ") || !relative {
			continue
		}
		fields := strings.Fields(strings.TrimPrefix(module, "# "))
		if len(fields) == 0 {
			continue
		}
		old := moduleVersion{Path: fields[0]}
		if len(fields) == 2 {
			old.Version = fields[1]
		}

		replacement = filepath.Join(root, replacement)
		if !workReplacements[old.spec()] && !workReplacements[old.Path] {
			if relative, err := filepath.Rel(staging, replacement); err == nil {
				replacement = filepath.ToSlash(relative)
				if !strings.HasPrefix(replacement, "../") {
					replacement = "./" + replacement
				}
			}
		}
		lines[i] = module + " => " + replacement
	}
	return os.WriteFile(path, []byte(strings.Join(lines, "\n")), fileMode)
}

// resourceOverlay 定位实际选中的 SDK；缓存中的 SDK 暂存后再替换其资源入口。
func resourceOverlay(ctx context.Context, options generate.Options, staging string) (string, error) {
	// 1. 先让 Go 解析选版，包括本地替换、工作区和 vendor。
	pkg, err := selectedResourcePackage(ctx, options)
	if err != nil {
		return "", err
	}
	raw, err := goCommand(ctx, options.Toolchain, options.Dir, "env", "GOMODCACHE")
	if err != nil {
		return "", err
	}
	relative, err := filepath.Rel(strings.TrimSpace(string(raw)), pkg.Dir)
	if err != nil || !filepath.IsLocal(relative) {
		return filepath.Join(pkg.Dir, resourceFile), nil
	}

	// 2. Go 拒绝覆盖 module cache。只复制已选中的 SDK，并在同一配置中重选。
	copyDir := filepath.Join(staging, "sdk")
	if err := os.CopyFS(copyDir, os.DirFS(pkg.Module.Dir)); err != nil {
		return "", fmt.Errorf("stage selected SDK %s: %w", pkg.Module.spec(), err)
	}
	command, configuration := "mod", options.ModFile
	if options.WorkFile != "" {
		command, configuration = "work", options.WorkFile
	}
	if _, err := goCommand(ctx, options.Toolchain, options.Dir, command, "edit", "-replace="+pkg.Module.spec()+"="+copyDir, configuration); err != nil {
		return "", err
	}
	pkg, err = selectedResourcePackage(ctx, options)
	if err != nil {
		return "", err
	}
	return filepath.Join(pkg.Dir, resourceFile), nil
}

type selectedPackage struct {
	Dir, ImportPath string
	GoFiles         []string
	Module          *struct {
		moduleVersion
		Dir     string
		Replace *struct {
			moduleVersion
			Dir string
		}
	}
	Error *struct{ Err string }
}

// selectedResourcePackage 检查所选 SDK 是否提供生成文件的替换入口。
func selectedResourcePackage(ctx context.Context, options generate.Options) (selectedPackage, error) {
	raw, err := targetGoCommand(ctx, options, "list", "-e", "-json", sdkPath, resourcePackage)
	if err != nil {
		return selectedPackage{}, err
	}
	var sdk, resources selectedPackage
	decoder := json.NewDecoder(bytes.NewReader(raw))
	for {
		var pkg selectedPackage
		if err := decoder.Decode(&pkg); err == io.EOF {
			break
		} else if err != nil {
			return selectedPackage{}, fmt.Errorf("decode selected SDK: %w", err)
		}
		switch pkg.ImportPath {
		case sdkPath:
			sdk = pkg
		case resourcePackage:
			resources = pkg
		}
	}
	if sdk.Error != nil {
		return resources, fmt.Errorf("resolve selected SDK %s: %s", sdkPath, sdk.Error.Err)
	}
	if !slices.Contains(resources.GoFiles, resourceFile) {
		selected := sdkPath
		if sdk.Module != nil {
			selected = sdk.Module.spec()
			if sdk.Module.Replace != nil {
				selected += " => " + sdk.Module.Replace.spec()
			}
		}
		return resources, fmt.Errorf("selected SDK %s (%s) lacks component resource support; upgrade the SDK to match alonabot", selected, sdk.Dir)
	}
	return resources, nil
}

// writeResourceOverlay 写入共享生成文件并登记其实际 Go 包路径。
func writeResourceOverlay(staging, virtual string, bindings []componentresources.Binding, standalone string, replacements map[string]string) error {
	source, err := generate.ResourceSource(bindings, standalone)
	if err != nil {
		return err
	}
	path := filepath.Join(staging, resourceFile)
	if err := os.WriteFile(path, source, fileMode); err != nil {
		return fmt.Errorf("stage generated resources: %w", err)
	}
	replacements[virtual] = path
	return nil
}

// writeBuildOverlay 保存本次构建使用的路径替换表。
func writeBuildOverlay(path string, replacements map[string]string) error {
	raw, err := json.Marshal(map[string]map[string]string{"Replace": replacements})
	if err != nil {
		return err
	}
	return os.WriteFile(path, raw, fileMode)
}
