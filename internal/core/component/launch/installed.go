package launch

import (
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/packages"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/shared/componentresources"
)

// SetBootstrapDatabase 根据组件角色和安装包声明，填写本次启动的数据库后端与迁移模式。
// 保留 database 中的其他字段，供 Core 准备数据库文件、SDK 打开数据库并执行迁移。
func SetBootstrapDatabase(
	database *pb.DatabaseDescriptor,
	role component.Role,
	declaration *manifest.Manifest,
) {
	// 1. 先重置为无业务数据库、无迁移，再按本次安装包声明覆盖。
	database.Backend = pb.DatabaseBackend_DATABASE_BACKEND_NONE
	database.MigrationMode = pb.MigrationMode_MIGRATION_MODE_NONE

	// 2. 映射 SDK 需要核对的迁移模式；未声明迁移时保持 NONE。
	// （即使角色不支持业务库也原样写入，供注册阶段按契约校验。）
	switch declaration.MigrationMode {
	case manifest.MigrationSelf:
		database.MigrationMode = pb.MigrationMode_MIGRATION_MODE_SELF
	case manifest.MigrationVersioned:
		database.MigrationMode = pb.MigrationMode_MIGRATION_MODE_VERSIONED
	}

	// 3. 为需要受管数据库的组件启用 SQLite。
	// managed_db 写入和声明了迁移的组件都需要数据库文件；
	// Adapter 的注册契约要求后端为 NONE，因此仅允许 Plugin、Agent 和 WebUI。
	supportsBusinessDatabase := role == component.RolePlugin ||
		role == component.RoleAgent ||
		role == component.RoleWebUI
	requiresBusinessDatabase := declaration.PrepareEffects == manifest.EffectsManagedDB ||
		database.MigrationMode != pb.MigrationMode_MIGRATION_MODE_NONE
	if supportsBusinessDatabase && requiresBusinessDatabase {
		database.Backend = pb.DatabaseBackend_DATABASE_BACKEND_SQLITE
	}
}

// InstalledDirectory 找到与当前安装摘要绑定的不可变包目录。
func InstalledDirectory(dir string, install component.Install) (string, error) {
	// MoveTo 已将版本与归档摘要前缀写入目录名；摘要绑定当前安装记录。
	digest := hex.EncodeToString(install.BuildDigest)
	if len(digest) < packages.DigestPrefixLength {
		return "", fmt.Errorf("component %s has invalid installed build digest", install.PluginID)
	}
	parent := filepath.Join(dir, "packages", install.PluginID)
	entries, err := os.ReadDir(parent)
	if err != nil {
		return "", err
	}
	var paths []string
	suffix := "-" + digest[:packages.DigestPrefixLength]
	for _, entry := range entries {
		version, matches := strings.CutSuffix(entry.Name(), suffix)
		if entry.IsDir() && matches && manifest.ValidVersion(version) {
			paths = append(paths, filepath.Join(parent, entry.Name()))
		}
	}
	if len(paths) != 1 {
		return "", fmt.Errorf("component %s: expected one installed package for build digest, found %d", install.PluginID, len(paths))
	}
	return paths[0], nil
}

// PackageResources 从安装目录读取规范配置 Schema 和文案资源。
func PackageResources(dir string) (componentresources.Resources, error) {
	// 1. 解析可选的组件配置与 Adapter 实例 Schema，返回规范化的资源声明。
	g := componentresources.Resources{I18n: make(map[string][]byte)}
	raw, err := os.ReadFile(filepath.Join(dir, "plugin_config_schema.json"))
	if err == nil {
		schema, problems := configschema.Parse(raw)
		if len(problems) != 0 {
			return g, fmt.Errorf("installed config schema: %v", problems)
		}
		g.ConfigSchema = schema.Canonical()
	} else if !errors.Is(err, os.ErrNotExist) {
		return g, err
	}

	raw, err = os.ReadFile(filepath.Join(dir, "adapter_config_schema.json"))
	if err == nil {
		schema, problems := configschema.Parse(raw)
		if len(problems) != 0 {
			return g, fmt.Errorf("installed adapter instance schema: %v", problems)
		}
		g.AdapterConfigSchema = schema.Canonical()
	} else if !errors.Is(err, os.ErrNotExist) {
		return g, err
	}

	// 2. 读取可选的文案目录，只把 JSON 文件加入待编译资源。
	files, err := os.ReadDir(filepath.Join(dir, "i18n"))
	if errors.Is(err, os.ErrNotExist) {
		return g, nil
	}
	if err != nil {
		return g, err
	}
	for _, file := range files {
		if file.IsDir() || !strings.HasSuffix(file.Name(), ".json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, "i18n", file.Name()))
		if err != nil {
			return g, err
		}
		g.I18n[file.Name()] = raw
	}
	return g, nil
}

// InstalledManifest 与启动共用安装身份核对，策略读取不会准备进程或业务资源。
func InstalledManifest(in component.Install, packageDir string) (*manifest.Result, error) {
	raw, err := os.ReadFile(filepath.Join(packageDir, "plugin.yaml"))
	if err != nil {
		return nil, err
	}
	parsed, err := manifest.Parse(raw)
	if err != nil {
		return nil, err
	}
	m := parsed.Manifest
	if m.ID != in.PluginID || m.Role != in.Role || m.AdapterID != in.AdapterID || m.Entrypoint != in.Entrypoint {
		return nil, fmt.Errorf("installed manifest identity differs from record for %s", in.PluginID)
	}
	if in.UsesRouteSnapshot() && (m.Source != in.Source || m.Version != in.Version) {
		return nil, &validate.Error{Code: pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, Message: fmt.Sprintf("installed manifest source or version differs for %s", in.PluginID)}
	}
	return parsed, nil
}
