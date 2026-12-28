// Package packages 通过 [HTTPHandler] 提供组件与页面操作，通过 [RPCHandler] 处理插件发起的包请求。
package packages

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"slices"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/component/catalog"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"github.com/AlonaBot/AlonaBot/internal/shared/componentresources"
)

// Example 解析组件示例路径并返回文件内容，非法路径或缺少文件时返回未找到。
func (s *HTTPHandler) Example(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	name := "examples/" + r.PathValue("path")
	if _, err := validate.PluginID(id); err != nil || !ValidStaticPath(name) {
		http.NotFound(w, r)
		return
	}

	file, err := s.exampleContent(r.Context(), id, name)
	if errors.Is(err, catalog.ErrStaticNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		staticError(w, err)
		return
	}
	defer file.close()

	contentType := ""
	switch path.Ext(name) {
	case ".png":
		contentType = "image/png"
	case ".jpg", ".jpeg":
		contentType = "image/jpeg"
	case ".webp":
		contentType = "image/webp"
	case ".gif":
		contentType = "image/gif"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Security-Policy", iconCSP)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, file.info.Name(), file.info.ModTime(), file.content)
}

// exampleContent 在组件锁内打开已安装程序包声明的示例文件。
func (s *HTTPHandler) exampleContent(ctx context.Context, id, name string) (*staticFile, error) {
	unlock := s.Locks.Lock(id)
	defer unlock()
	in, err := s.Store.Component.GetInstall(ctx, id)
	if errors.Is(err, database.ErrNotFound) || err == nil && (in.Uninstalled || in.Source == component.DevelopmentSource) {
		return nil, catalog.ErrStaticNotFound
	}
	if err != nil {
		return nil, err
	}

	// 1. 用 Active 对应的已提交 Journal 选包，更新中的候选与 Pending 不参与图片选择。
	active, err := s.Store.Component.Active(ctx, id)
	if err != nil {
		return nil, err
	}
	if active == "" {
		return nil, catalog.ErrStaticNotFound
	}
	records, err := s.Store.Component.Journals(ctx, id)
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
	defer schemaFile.close()
	raw, err := io.ReadAll(schemaFile.content)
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
