package manage

import (
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"golang.org/x/text/language"
)

type page struct {
	Path    string `json:"path"`
	Title   string `json:"title"`
	Purpose string `json:"purpose,omitempty"`
	Icon    string `json:"icon,omitempty"` // 组件提供的 SVG 全文。
}

// pages 返回当前组件运行路由公开的页面入口，按请求语言选择展示文案。
func (s *Service) pages(id string, locales []string) []page {
	pages := make([]page, 0)
	// 直接使用管理服务的调用方可以只装配持久状态，页面来自运行路由。
	if s.opt.Router == nil {
		return pages
	}
	plugin, ok := s.opt.Router.Plugin(id)
	if !ok {
		return pages
	}
	for _, route := range plugin.Routes() {
		if route.Kind != pb.RouteKind_ROUTE_KIND_HTTP || route.PageTitle == "" {
			continue
		}
		title := route.PageTitle
		path := route.GetHttp().GetPath()
		if catalog := plugin.Messages(); catalog != nil {
			title = catalog.PageTitle(locales, path, title)
		}
		pages = append(pages, page{Path: path, Title: title, Purpose: route.GetPagePurpose(), Icon: route.GetPageIcon()})
	}
	return pages
}

// pageLanguages 将 Accept-Language 解析为按偏好排序的语言标签。
func pageLanguages(header string) []string {
	tags, _, err := language.ParseAcceptLanguage(header)
	if err != nil {
		return nil
	}
	locales := make([]string, 0, len(tags))
	for _, tag := range tags {
		locales = append(locales, tag.String())
	}
	return locales
}
