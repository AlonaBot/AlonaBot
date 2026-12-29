package component

import (
	"fmt"
	"log/slog"
	"net/url"

	"github.com/AlonaBot/AlonaBot/contracts/i18n"
	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
)

// PagePrefix 避开 WebUI 自身的 /pages/ 前端路由。
const PagePrefix = "/plugin-pages/"

// PageOptions 指定列出组件扩展页面时的语言偏好与可选会话授权签发函数。
type PageOptions struct {
	Locales []string
	// Grant 在已认证管理会话下将发布代次转换为会话授权标识；返回空串时沿用原代次。
	Grant func(componentID, revision string, items []manifest.Page) string
}

// Links 使用给定的版本或授权地址生成本地化页面链接。
func Links(in component.Install, p *manifest.Pages, files map[string][]byte, revision string, locales []string) []Page {
	catalog, problems := i18n.Parse(files)
	if len(problems) > 0 {
		catalog = nil
		slog.Error(fmt.Sprintf("Invalid page translations for component %s: %v", in.PluginID, problems), "plugin_id", in.PluginID)
	}
	base := PagePrefix + in.PluginID + "/" + revision + "/"
	result := make([]Page, 0, len(p.Items))
	for _, item := range p.Items {
		row := Page{ComponentID: in.PluginID, ID: item.ID, Title: item.Title, Entry: (&url.URL{Path: base + item.Entry}).EscapedPath()}
		if item.Icon != "" {
			row.Icon = (&url.URL{Path: base + item.Icon}).EscapedPath()
		}
		if catalog != nil {
			row.Title = catalog.TranslatePage(locales, item.ID, item.Title)
		}
		result = append(result, row)
	}
	return result
}
