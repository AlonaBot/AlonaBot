package catalog

import (
	"context"
	"errors"
	"io/fs"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	"github.com/AlonaBot/AlonaBot/internal/core/packages"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
)

// ErrStaticNotFound 表示当前代次没有可读取的静态资源。
var ErrStaticNotFound = errors.New("static file not found")

// PageSource 从同一份开发描述或不可变安装包取得页面声明和代次。
func (s *Reader) PageSource(ctx context.Context, in component.Install) (*manifest.Manifest, fs.FS, map[string][]byte, string, error) {
	if in.Source == component.DevelopmentSource && s.DevelopmentPages != nil {
		m, root, files, revision := s.DevelopmentPages(in.PluginID)
		if m == nil {
			return nil, nil, nil, "", ErrStaticNotFound
		}
		return m, root, files, revision, nil
	}
	m, err := s.Manifest(ctx, in.PluginID)
	if err != nil || m.Pages == nil || in.Source == component.DevelopmentSource {
		return m, nil, nil, "", err
	}
	return m, nil, nil, packages.DirectoryName(in.Version, in.BuildDigest), nil
}
