package packages

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/AlonaBot/AlonaBot/contracts/release"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/shared/adminapi"
)

// BundledPackage 定位发行物中指定组件的唯一平台归档。
func BundledPackage(dir, id string) (adminapi.InstallRequest, error) {
	req := adminapi.InstallRequest{ID: id}
	if _, err := validate.PluginID(id); err != nil {
		return req, err
	}
	directory := filepath.Join(dir, id)
	entries, err := os.ReadDir(directory)
	if err != nil {
		return req, fmt.Errorf("read bundled %s: %w", id, err)
	}
	publication := release.GitHubRelease{}
	for _, entry := range entries {
		if entry.Type().IsRegular() {
			publication.Assets = append(publication.Assets, release.Download{Name: entry.Name()})
		}
	}
	asset, err := publication.Select(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return req, fmt.Errorf("select bundled %s: %w", id, err)
	}
	req.Archive, err = filepath.Abs(filepath.Join(directory, asset.Name))
	return req, err
}
