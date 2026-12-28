package component

import (
	"fmt"
	"log/slog"
	"net/url"

	"github.com/AlonaBot/AlonaBot/contracts/i18n"
	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/shared/adminapi"
)

// PagePrefix 避开 WebUI 自身的 /pages/ 前端路由。
const PagePrefix = "/plugin-pages/"

// PageLinks 仅在管理页面需要签发会话地址时提供。
type PageLinks func(component.Install, *manifest.Pages, map[string][]byte, string) []adminapi.Page

// Links 使用给定的版本或授权地址生成本地化页面链接。
func Links(in component.Install, p *manifest.Pages, files map[string][]byte, revision string, locales []string) []adminapi.Page {
	catalog, problems := i18n.Parse(files)
	if len(problems) > 0 {
		catalog = nil
		slog.Error(fmt.Sprintf("Invalid page translations for component %s: %v", in.PluginID, problems), "plugin_id", in.PluginID)
	}
	base := PagePrefix + in.PluginID + "/" + revision + "/"
	result := make([]adminapi.Page, 0, len(p.Items))
	for _, item := range p.Items {
		row := adminapi.Page{ComponentID: in.PluginID, ID: item.ID, Title: item.Title, Entry: (&url.URL{Path: base + item.Entry}).EscapedPath()}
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
