package component

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"slices"
	"strings"
	"sync"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	"github.com/AlonaBot/AlonaBot/internal/core/component/catalog"
	"github.com/AlonaBot/AlonaBot/internal/core/packages"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"github.com/AlonaBot/AlonaBot/internal/shared/componentresources"
	"github.com/AlonaBot/AlonaBot/internal/shared/concurrent"
)

const webUIIndex = "index.html"

var (
	// ErrNoWebUI 表示当前没有已启用的 WebUI 组件。
	ErrNoWebUI = errors.New("no enabled WebUI; use alonabot plugin install to install a WebUI component")
	// ErrStaticRegular 表示目标静态路径不是普通文件。
	ErrStaticRegular = errors.New("static path is not a regular file")
	// ErrStaticDir 表示访问静态目录时缺少尾部斜杠。
	ErrStaticDir = errors.New("static directory requires a trailing slash")
)

// StaticFile 保存已打开的组件静态文件句柄及响应所需的元数据。
type StaticFile struct {
	Content io.ReadSeeker
	Stat    fs.FileInfo
	file    fs.File
}

// Close 关闭静态文件句柄，关闭失败时记录原因。
func (f *StaticFile) Close() {
	if err := f.file.Close(); err != nil {
		slog.Error(fmt.Sprintf("Failed to close a component static file: %v", err), "error", err)
	}
}

// Assets 负责在锁与目录隔离下读取 WebUI、图标、示例图和扩展页面文件。
type Assets struct {
	Catalog          *catalog.Reader
	CatalogLock      *sync.Mutex
	Locks            *concurrent.KeyedLock[string]
	DevelopmentWebUI fs.FS
}

// OpenWebUI 从开发资源或首个已启用的安装包中打开 WebUI 内容，返回后由调用方关闭。
func (s *Assets) OpenWebUI(ctx context.Context, name string) (*StaticFile, error) {
	if s.DevelopmentWebUI != nil {
		return staticContent(s.DevelopmentWebUI, "", name)
	}

	// 1. 采用安装和替换共用的目录锁、组件锁顺序，选定首个已启用的安装版 WebUI。
	// 选包并打开文件后释放，响应始终读取同一句柄。
	s.CatalogLock.Lock()
	defer s.CatalogLock.Unlock()
	installs, err := s.Catalog.Records.Installs(ctx)
	if err != nil {
		return nil, err
	}
	for _, in := range installs {
		if in.Role != component.RoleWebUI || in.Uninstalled {
			continue
		}
		unlock := s.Locks.Lock(in.PluginID)
		enabled, err := s.Catalog.Records.Enabled(ctx, in.PluginID)
		if err != nil {
			unlock()
			return nil, err
		}
		if !enabled {
			unlock()
			continue
		}
		defer unlock()

		// 2. 核对选定安装包的声明及 Admin API 兼容性，再打开其资源目录。
		m, err := s.Catalog.Manifest(ctx, in.PluginID)
		if err != nil {
			return nil, fmt.Errorf("read WebUI manifest: %w", err)
		}
		if m.Role != component.RoleWebUI {
			return nil, errors.New("installed WebUI manifest has a different role")
		}
		if err := packages.CheckWebUIVersion(m); err != nil {
			return nil, err
		}

		root, err := os.OpenRoot(s.Catalog.Directory(in))
		if err != nil {
			return nil, err
		}
		defer closeStaticRoot(root)

		// 3. 先核对已安装的入口文件，再打开请求的资源。
		// 已安装入口损坏应报告安装故障，避免资源请求把缺失静态根当作普通 404。
		index, err := componentresources.StaticStat(root.FS(), m.Assets+"/"+webUIIndex)
		if err != nil {
			return nil, err
		}
		if !index.Mode().IsRegular() {
			return nil, errors.New("installed WebUI index is not a regular file")
		}
		return staticContent(root.FS(), m.Assets+"/", name)
	}

	return nil, ErrNoWebUI
}

// OpenIcon 在组件锁内按声明打开已安装组件的图标，并返回 HTTP 内容类型。
func (s *Assets) OpenIcon(ctx context.Context, id string) (*StaticFile, string, error) {
	// 1. 在组件锁内核对安装记录和图标声明，根据声明的扩展名确定内容类型。
	unlock := s.Locks.Lock(id)
	defer unlock()
	in, err := s.Catalog.Records.GetInstall(ctx, id)
	if errors.Is(err, database.ErrNotFound) || err == nil && (in.Uninstalled || in.Source == component.DevelopmentSource) {
		return nil, "", catalog.ErrStaticNotFound
	}
	if err != nil {
		return nil, "", err
	}

	m, err := s.Catalog.Manifest(ctx, id)
	if err != nil {
		return nil, "", err
	}

	contentType := ""
	switch path.Ext(m.Icon) {
	case ".svg":
		contentType = "image/svg+xml"
	case ".png":
		contentType = "image/png"
	case ".webp":
		contentType = "image/webp"
	default:
		return nil, "", catalog.ErrStaticNotFound
	}

	// 2. 从受限的安装目录打开图标，只对存在且为普通文件的图标返回句柄。
	root, err := os.OpenRoot(s.Catalog.Directory(in))
	if err != nil {
		return nil, "", err
	}
	defer closeStaticRoot(root)
	info, err := componentresources.StaticStat(root.FS(), m.Icon)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, componentresources.ErrStaticSymlink) || err == nil && !info.Mode().IsRegular() {
		return nil, "", catalog.ErrStaticNotFound
	}
	if err != nil {
		return nil, "", err
	}
	file, err := openStaticFile(root.FS(), m.Icon)
	return file, contentType, err
}

// OpenExample 在组件锁内打开已安装程序包 Schema 声明的示例图片。
func (s *Assets) OpenExample(ctx context.Context, id, name string) (*StaticFile, error) {
	unlock := s.Locks.Lock(id)
	defer unlock()
	in, err := s.Catalog.Records.GetInstall(ctx, id)
	if errors.Is(err, database.ErrNotFound) || err == nil && (in.Uninstalled || in.Source == component.DevelopmentSource) {
		return nil, catalog.ErrStaticNotFound
	}
	if err != nil {
		return nil, err
	}

	// 1. 用 Active 对应的已提交 Journal 选包，更新中的候选与 Pending 不参与图片选择。
	active, err := s.Catalog.Records.Active(ctx, id)
	if err != nil {
		return nil, err
	}
	if active == "" {
		return nil, catalog.ErrStaticNotFound
	}
	records, err := s.Catalog.Records.Journals(ctx, id)
	if err != nil {
		return nil, err
	}
	directory := ""
	for _, record := range records {
		if record.NewGeneration == active && record.Phase == component.JournalCommitted {
			directory = record.PackageDir
			break
		}
	}
	if directory == "" {
		return nil, errors.New("active generation has no committed package directory")
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, err
	}
	defer closeStaticRoot(root)

	// 2. schema 决定可读取的图片白名单，打开后的文件句柄保持到响应结束。
	schemaFile, err := openStaticFile(root.FS(), "plugin_config_schema.json")
	if errors.Is(err, fs.ErrNotExist) {
		return nil, catalog.ErrStaticNotFound
	}
	if err != nil {
		return nil, err
	}
	defer schemaFile.Close()
	raw, err := io.ReadAll(schemaFile.Content)
	if err != nil {
		return nil, err
	}
	schema, problems := configschema.Parse(raw)
	if len(problems) != 0 {
		return nil, fmt.Errorf("invalid active config schema: %v", problems)
	}
	if !slices.Contains(schema.ExampleImages(), name) {
		return nil, catalog.ErrStaticNotFound
	}
	info, err := componentresources.StaticStat(root.FS(), name)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, componentresources.ErrStaticSymlink) || err == nil && !info.Mode().IsRegular() {
		return nil, catalog.ErrStaticNotFound
	}
	if err != nil {
		return nil, err
	}
	return openStaticFile(root.FS(), name)
}

// OpenPage 在组件锁内核对当前发布代次并打开扩展页面文件，不触发组件唤醒。
func (s *Assets) OpenPage(ctx context.Context, id, revision, name string) (*StaticFile, error) {
	file, err := s.openPage(ctx, id, revision, name)
	if err != nil && isStaticMissing(err) {
		return nil, catalog.ErrStaticNotFound
	}
	return file, err
}

// openPage 读取安装状态、发布代次与页面资源，返回底层错误供统一归类。
func (s *Assets) openPage(ctx context.Context, id, revision, name string) (*StaticFile, error) {
	unlock := s.Locks.Lock(id)
	defer unlock()
	in, err := s.Catalog.Records.GetInstall(ctx, id)
	if err != nil {
		return nil, err
	}
	if in.Uninstalled {
		return nil, catalog.ErrStaticNotFound
	}
	enabled, err := s.Catalog.Records.Enabled(ctx, id)
	if err != nil {
		return nil, err
	}
	if !enabled {
		return nil, catalog.ErrStaticNotFound
	}
	m, root, _, current, err := s.Catalog.PageSource(ctx, in)
	if err != nil {
		return nil, err
	}
	if m.Pages == nil || current != revision {
		return nil, catalog.ErrStaticNotFound
	}
	if in.Source != component.DevelopmentSource {
		dir, err := os.OpenRoot(s.Catalog.Directory(in))
		if err != nil {
			return nil, err
		}
		defer func() {
			if err := dir.Close(); err != nil {
				slog.Error(fmt.Sprintf("Failed to close the page root of component %s: %v", id, err), "plugin_id", id, "error", err)
			}
		}()
		root = dir.FS()
	}
	return openStaticFile(root, m.Pages.Dir+"/"+name)
}

// isStaticMissing 判断页面打开失败是否应按静态资源不存在处理。
func isStaticMissing(err error) bool {
	return errors.Is(err, catalog.ErrStaticNotFound) ||
		errors.Is(err, componentresources.ErrStaticSymlink) ||
		errors.Is(err, ErrStaticRegular) ||
		errors.Is(err, fs.ErrNotExist) ||
		errors.Is(err, database.ErrNotFound)
}

// closeStaticRoot 关闭目录句柄，已交给响应方的文件仍由响应方关闭。
func closeStaticRoot(root *os.Root) {
	if err := root.Close(); err != nil {
		slog.Error("Failed to close the component static directory", "error", err)
	}
}

// staticContent 解析静态资源路径并处理目录和首页回退。
func staticContent(fsys fs.FS, prefix, name string) (*StaticFile, error) {
	if name == "" {
		return openStaticFile(fsys, prefix+webUIIndex)
	}
	info, err := componentresources.StaticStat(fsys, prefix+strings.TrimSuffix(name, "/"))
	if err == nil {
		if info.IsDir() {
			if !strings.HasSuffix(name, "/") {
				return nil, ErrStaticDir
			}
			file, err := openStaticFile(fsys, prefix+strings.TrimSuffix(name, "/")+"/"+webUIIndex)
			if errors.Is(err, fs.ErrNotExist) {
				err = errors.Join(catalog.ErrStaticNotFound, err)
			}
			return file, err
		}
		if strings.HasSuffix(name, "/") || !info.Mode().IsRegular() {
			return nil, catalog.ErrStaticNotFound
		}
		return openStaticFile(fsys, prefix+name)
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if path.Ext(path.Base(strings.TrimSuffix(name, "/"))) != "" {
		return nil, errors.Join(catalog.ErrStaticNotFound, err)
	}
	return openStaticFile(fsys, prefix+webUIIndex)
}

// openStaticFile 打开常规静态文件并取得响应所需的元数据。
func openStaticFile(fsys fs.FS, name string) (*StaticFile, error) {
	info, err := componentresources.StaticStat(fsys, name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: %q", ErrStaticRegular, name)
	}
	file, err := fsys.Open(name)
	if err != nil {
		return nil, err
	}
	if content, ok := file.(io.ReadSeeker); ok {
		return &StaticFile{Content: content, Stat: info, file: file}, nil
	}
	// shortcut: 开发 FS 不支持 Seek 时整文件缓冲；大资源应使用可 Seek 的文件系统。
	slog.Warn(fmt.Sprintf("Buffering development WebUI file %s because it does not support seeking", name), "path", name)
	body, readErr := io.ReadAll(file)
	if readErr != nil {
		return nil, errors.Join(readErr, file.Close())
	}
	return &StaticFile{Content: bytes.NewReader(body), Stat: info, file: file}, nil
}
