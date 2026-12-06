package app

import (
	"context"

	"github.com/AlonaBot/AlonaBot/internal/core/runtime"
)

// commandMetadata 返回当前开发描述或已安装清单的名称和简介。
func (a *assembly) commandMetadata(ctx context.Context, id string) (string, string, error) {
	if entry, ok := a.runtime.Development(id); ok {
		return entry.Manifest.Name, entry.Manifest.Description, nil
	}
	in, err := a.store.GetInstall(ctx, id)
	if err != nil {
		return "", "", err
	}
	dir, err := runtime.InstalledDirectory(a.dir, in)
	if err != nil {
		return "", "", err
	}
	parsed, err := runtime.InstalledManifest(in, dir)
	if err != nil {
		return "", "", err
	}
	return parsed.Manifest.Name, parsed.Manifest.Description, nil
}
