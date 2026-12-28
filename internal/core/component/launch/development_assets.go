package launch

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	"github.com/AlonaBot/AlonaBot/internal/shared/componentresources"
)

const (
	developmentPackage       = ".alonabot-package"
	developmentPackageMarker = ".managed-by-alonabot"
)

// ReleaseDevelopmentAssets 发布本次资源，并仅在确认 Core 所有权后清理旧副本。
func ReleaseDevelopmentAssets(dataDir string, assets fs.FS) (_ string, err error) {
	// 1. 区分 Core 发布目录与同名的现有组件数据。
	destination := filepath.Join(dataDir, developmentPackage)
	managed, err := managedDevelopmentPackage(destination)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	if assets == nil {
		if managed {
			return "", os.RemoveAll(destination)
		}
		return "", nil
	}
	if err == nil && !managed {
		return "", fmt.Errorf("component asset directory %q already exists without a Core ownership marker", destination)
	}

	// 2. 完整复制新副本，复制失败时保留上一份资源。
	staging, err := os.MkdirTemp(dataDir, developmentPackage+"-")
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(staging)) }()
	if err := copyDevelopmentAssets(filepath.Join(staging, componentresources.AssetsDirectory), assets); err != nil {
		return "", fmt.Errorf("copy component assets: %w", err)
	}

	// 3. 创建受管命名空间时拒绝已出现的同名路径，然后发布本次资源。
	if !managed {
		if err := os.Mkdir(destination, 0o700); err != nil {
			return "", err
		}
		if err := os.WriteFile(filepath.Join(destination, developmentPackageMarker), nil, 0o600); err != nil {
			return "", errors.Join(err, os.Remove(destination))
		}
	}
	published := filepath.Join(destination, componentresources.AssetsDirectory)
	if managed {
		if err := os.RemoveAll(published); err != nil {
			return "", err
		}
	}
	if err := os.Rename(filepath.Join(staging, componentresources.AssetsDirectory), published); err != nil {
		return "", err
	}
	return destination, nil
}

// managedDevelopmentPackage 仅接受真实目录中的 Core 标记文件，保留目录本身的缺失错误。
func managedDevelopmentPackage(directory string) (bool, error) {
	info, err := os.Lstat(directory)
	if err != nil || !info.IsDir() {
		return false, err
	}
	marker, err := os.Lstat(filepath.Join(directory, developmentPackageMarker))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return marker.Mode().IsRegular(), nil
}

// copyDevelopmentAssets 按安装包的条目规则把普通文件与目录复制到新目录。
func copyDevelopmentAssets(directory string, assets fs.FS) error {
	return fs.WalkDir(assets, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if name != "." {
			if err := manifest.ValidateRelPath(name); err != nil {
				return err
			}
		}
		local, err := filepath.Localize(name)
		if err != nil {
			return fmt.Errorf("resource %q: %w", name, err)
		}

		destination := filepath.Join(directory, local)
		switch {
		case entry.IsDir():
			return os.Mkdir(destination, 0o700)
		case entry.Type().IsRegular():
			return copyDevelopmentAsset(assets, name, destination)
		default:
			return fmt.Errorf("resource %q must be a regular file or directory, got %s", name, entry.Type())
		}
	})
}

// copyDevelopmentAsset 写入一个普通文件，保留源文件名和读写错误。
func copyDevelopmentAsset(assets fs.FS, name, destination string) (err error) {
	source, err := assets.Open(name)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, source.Close()) }()

	info, err := source.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("resource %q must be a regular file, got %s", name, info.Mode().Type())
	}
	file, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600|info.Mode().Perm()&0o100)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	_, err = io.Copy(file, source)
	if err != nil {
		return fmt.Errorf("copy resource %q: %w", name, err)
	}
	return nil
}
