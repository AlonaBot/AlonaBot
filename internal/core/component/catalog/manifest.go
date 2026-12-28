package catalog

import (
	"context"
	"os"
	"path/filepath"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	"github.com/AlonaBot/AlonaBot/internal/core/candidate"
	"github.com/AlonaBot/AlonaBot/internal/core/packages"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
)

// Directory 根据安装身份计算不可变程序包的目录路径。
func (s *Reader) Directory(in component.Install) string {
	return filepath.Join(s.PackageDir, in.PluginID, packages.DirectoryName(in.Version, in.BuildDigest))
}

// Manifest 读取开发声明或已安装程序包的 manifest。
func (s *Reader) Manifest(ctx context.Context, id string) (*manifest.Manifest, error) {
	if m, ok := s.Development[id]; ok {
		return m, nil
	}
	in, err := s.Records.GetInstall(ctx, id)
	if err != nil {
		return nil, problem.Failure(err)
	}
	raw, err := os.ReadFile(filepath.Join(s.Directory(in), "plugin.yaml"))
	if err != nil {
		return nil, problem.Failure(err)
	}
	parsed, err := manifest.Parse(raw)
	if err != nil {
		return nil, problem.Failure(err)
	}
	return parsed.Manifest, nil
}

// GenerationDatabase 按开发态或受管代次计算组件数据库路径。
func (s *Reader) GenerationDatabase(in component.Install, generation string) string {
	if in.Source == component.DevelopmentSource {
		return filepath.Join(filepath.Dir(s.PackageDir), "plugins", in.PluginID, "dev.sqlite")
	}
	return candidate.DatabasePath(filepath.Join(filepath.Dir(s.PackageDir), "plugins", in.PluginID), generation)
}
