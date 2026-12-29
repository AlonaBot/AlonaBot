// Package changelog 提供发行记录的管理入口。
package changelog

import (
	"net/http"

	"github.com/AlonaBot/AlonaBot/internal/api/internal/response"
)

// Package 读取已安装程序包的发行记录，按请求语言选择条目。
func (s *Handler) Package(w http.ResponseWriter, r *http.Request) {
	result, err := s.Service.Package(r.Context(), r.PathValue("id"), r.Header.Get("Accept-Language"))
	response.Respond(w, result, err)
}

// Core 从内置发行记录中返回所选语言的 Core 变更条目。
func (s *Handler) Core(w http.ResponseWriter, r *http.Request) {
	response.Respond(w, s.Service.Core(r.Header.Get("Accept-Language")), nil)
}
