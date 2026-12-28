// Package build 提供构建环境的管理入口。
package build

import (
	"net/http"

	"github.com/AlonaBot/AlonaBot/internal/api/internal/response"
	"github.com/AlonaBot/AlonaBot/internal/shared/adminapi"
)

// Register 注册构建环境查询与缓存清理，清理时排除正在运行的源码构建。
func (s *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET "+adminapi.Prefix+"/core/build-environment", func(w http.ResponseWriter, r *http.Request) {
		result, err := s.Builder.InspectEnvironment(r.Context())
		response.Respond(w, result, err)
	})

	// part=toolchain 或 cache 只删除一部分，省略时两者都删除；源码构建运行时返回 412。
	mux.HandleFunc("DELETE "+adminapi.Prefix+"/core/build-environment", func(w http.ResponseWriter, r *http.Request) {
		result, err := s.Builder.CleanEnvironment(r.Context(), r.URL.Query().Get("part"))
		response.Respond(w, result, err)
	})
}
