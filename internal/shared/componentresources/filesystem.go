package componentresources

import (
	"errors"
	"fmt"
	"io/fs"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
)

// PrivateMetadata 保留工程清单原文、Adapter 的插件配置 Schema 和延后报告的读取错误。
type PrivateMetadata struct {
	pageRoot     fs.FS
	project      []byte
	pluginSchema []byte
	readError    error
}

// privateMetadata 让隐藏字段随公开声明一起传递。
func (p PrivateMetadata) privateMetadata() PrivateMetadata { return p }

// MetadataFromFS 读取工程清单及其资源，读取错误保留到启动时报告。
func MetadataFromFS(files fs.FS) (Metadata, PrivateMetadata) {
	// 1. 读取工程身份，同时保留完整的工程清单原文。
	var metadata Metadata
	var hidden PrivateMetadata
	if files == nil {
		hidden.readError = errors.New("component filesystem is nil")
		return metadata, hidden
	}
	raw, err := fs.ReadFile(files, ManifestFile)
	role := manifest.RolePlugin
	if err == nil {
		var parsed *manifest.Result
		parsed, err = manifest.ParseProject(raw)
		if err == nil {
			m := parsed.Manifest
			metadata.ID, metadata.Name, metadata.Version = m.ID, m.Name, m.Version
			hidden.project, role = raw, m.Role
			if m.Pages != nil {
				hidden.pageRoot = files
			}
		}
	}
	if err != nil {
		hidden.readError = fmt.Errorf("%s: %w", ManifestFile, err)
	}

	// 2. 账号配置与 Adapter 自身的配置分开保存。
	plugin, pluginErr := readOptional(files, PluginSchemaFile)
	account, accountErr := readOptional(files, AdapterSchemaFile)
	metadata.ConfigSchema = plugin
	if role == manifest.RoleAdapter {
		metadata.ConfigSchema, hidden.pluginSchema = account, plugin
	} else if account != nil && err == nil {
		hidden.readError = fmt.Errorf("%s requires role adapter in %s", AdapterSchemaFile, ManifestFile)
	}
	var i18nErr, assetsErr error
	metadata.I18n, i18nErr = Subdirectory(files, I18nDirectory)
	metadata.Assets, assetsErr = Subdirectory(files, AssetsDirectory)
	hidden.readError = errors.Join(hidden.readError, pluginErr, accountErr, i18nErr, assetsErr)
	return metadata, hidden
}

// readOptional 读取声明的 Schema；文件不存在时返回 nil，其他读取失败原样保留。
func readOptional(files fs.FS, name string) ([]byte, error) {
	data, err := fs.ReadFile(files, name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return data, nil
}

// WithPrivateMetadata 把当前公开声明与原始文件系统读取状态合并为完整的 Metadata。
func WithPrivateMetadata(source interface{ privateMetadata() PrivateMetadata }, m Metadata) Metadata {
	p := source.privateMetadata()
	m.Project, m.PluginSchema, m.Err, m.PageRoot = p.project, p.pluginSchema, p.readError, p.pageRoot
	return m
}

// ErrStaticSymlink 表示资源路径中的任一级是符号链接。
var ErrStaticSymlink = errors.New("static path is a symbolic link")

// StaticStat 在打开文件前逐级拒绝链接，保留实际 I/O 错误供响应层记录。
func StaticStat(fsys fs.FS, name string) (fs.FileInfo, error) {
	if err := manifest.ValidateRelPath(name); err != nil {
		return nil, err
	}
	var info fs.FileInfo
	for i := 0; i <= len(name); i++ {
		if i < len(name) && name[i] != '/' {
			continue
		}
		var err error
		info, err = fs.Lstat(fsys, name[:i])
		if err != nil {
			return nil, err
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return nil, fmt.Errorf("%w: %q", ErrStaticSymlink, name[:i])
		}
	}
	return info, nil
}
