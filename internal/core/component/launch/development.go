// Package launch 准备已安装和开发组件所需的清单、资源和启动参数。
package launch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/host"
	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"github.com/AlonaBot/AlonaBot/internal/shared/componentresources"
	"github.com/AlonaBot/AlonaBot/internal/shared/inproc"
)

// EmptyConfig 是未声明配置的组件在握手时使用的空对象。
const EmptyConfig = "{}"
const defaultLocale = "en-US"

// DevelopmentSource 让装配方在启动期解析一次开发描述并取得完整错误。
type DevelopmentSource func() (Development, error)

// Development 描述开发组件本次启动所需的构建产物或 SDK 入口。
type Development struct {
	Manifest               *manifest.Manifest
	Binding                componentresources.Binding
	Executable, PackageDir string
	Digest                 []byte
	PageRevision           string // 开发描述每次发布时分配，独立于可执行文件摘要。
	Stdio                  bool
	RunInProcess           func(*inproc.Launch) error
}

// DevelopmentSecretPaths 读取开发配置的秘密字段路径，保留切片形式供握手、点分隔形式供状态库。
func DevelopmentSecretPaths(schema *configschema.Schema) ([][]string, []string) {
	if schema == nil {
		return nil, nil
	}
	patterns := schema.SecretPaths()
	paths := make([]string, 0, len(patterns))
	for _, path := range patterns {
		paths = append(paths, strings.Join(path, "."))
	}
	return patterns, paths
}

// DevelopmentDatabase 为已有的版本化开发库选择重载，让 SDK 检查新增迁移。
func DevelopmentDatabase(pluginDir string, mode manifest.MigrationMode) (*pb.DatabaseDescriptor, error) {
	const databaseFile = "dev.sqlite"

	path := filepath.Join(pluginDir, databaseFile)
	reason := pb.ActivationReason_ACTIVATION_REASON_RESUME
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		reason = pb.ActivationReason_ACTIVATION_REASON_FIRST_INSTALL
	} else if err != nil {
		return nil, fmt.Errorf("stat %s: %w", path, err)
	} else if mode == manifest.MigrationVersioned {
		reason = pb.ActivationReason_ACTIVATION_REASON_RELOAD
	}
	return &pb.DatabaseDescriptor{Backend: pb.DatabaseBackend_DATABASE_BACKEND_SQLITE,
		SqlitePath: path, ActivationReason: reason, MigrationMode: pb.MigrationMode_MIGRATION_MODE_UNSPECIFIED}, nil
}

// StartupCleanupError 从启动错误链中移除取消，保留真实的启动与资源清理失败。
func StartupCleanupError(err error) error {
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		var remaining []error
		for _, cause := range joined.Unwrap() {
			remaining = append(remaining, StartupCleanupError(cause))
		}
		return errors.Join(remaining...)
	}
	// 单一包装链里也可能包含合并错误；有其他失败时保留整个包装及原始说明。
	for cause := errors.Unwrap(err); cause != nil; cause = errors.Unwrap(cause) {
		if _, ok := cause.(interface{ Unwrap() []error }); ok && StartupCleanupError(cause) != nil {
			return err
		}
	}
	if errors.Is(err, context.Canceled) || database.Interrupted(err) {
		return nil
	}
	var failure *validate.Error
	if errors.As(err, &failure) && failure.Code == pb.ErrorCode_ERROR_CODE_CANCELLED {
		return nil
	}
	var phase *host.PhaseError
	if errors.As(err, &phase) && phase.Code == pb.ErrorCode_ERROR_CODE_CANCELLED {
		return nil
	}
	return err
}

// Bootstrap 提供普通组件启动所需的空配置与数据库描述。
func Bootstrap(generation string) *pb.Bootstrap {
	return &pb.Bootstrap{ProfileOverridesJson: "{}", GenerationId: generation, CandidateConfigJson: EmptyConfig, DefaultLocale: defaultLocale,
		DatabaseDescriptor: &pb.DatabaseDescriptor{Backend: pb.DatabaseBackend_DATABASE_BACKEND_NONE, MigrationMode: pb.MigrationMode_MIGRATION_MODE_NONE}, LogLevel: pb.LogLevel_LOG_LEVEL_INFO}
}
