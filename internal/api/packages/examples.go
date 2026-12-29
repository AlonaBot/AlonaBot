// Package packages 通过 [HTTPHandler] 提供组件与页面操作，通过 [RPCHandler] 处理插件发起的包请求。
package packages

import (
	"errors"
	"net/http"
	"path"

	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/component/catalog"
)

// Example 解析组件示例路径并返回文件内容，非法路径或缺少文件时返回未找到。
func (s *HTTPHandler) Example(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	name := "examples/" + r.PathValue("path")
	if _, err := validate.PluginID(id); err != nil || !ValidStaticPath(name) {
		http.NotFound(w, r)
		return
	}

	file, err := s.Assets.OpenExample(r.Context(), id, name)
	if errors.Is(err, catalog.ErrStaticNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		staticError(w, err)
		return
	}
	defer file.Close()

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
	http.ServeContent(w, r, file.Stat.Name(), file.Stat.ModTime(), file.Content)
}
