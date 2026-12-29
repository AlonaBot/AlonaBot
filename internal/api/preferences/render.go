package preferences

import (
	"encoding/json"
	"net/http"

	"github.com/AlonaBot/AlonaBot/internal/api/internal/response"
	"github.com/AlonaBot/AlonaBot/internal/shared/httpapi"
)

// renderRoutes 登记渲染设置、服务状态与真实试渲染的管理入口，凭据只返回设置状态。
func (s *Handler) renderRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+httpapi.Prefix+"/core/render", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		response.Respond(w, s.Service.RenderConfig(), nil)
	})
	mux.HandleFunc("PUT "+httpapi.Prefix+"/core/render", func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Enabled  *bool           `json:"enabled"`
			Endpoint *string         `json:"endpoint"`
			Token    json.RawMessage `json:"token"`
		}
		if err := response.Decode(r, &request); err != nil {
			response.Respond(w, nil, err)
			return
		}
		response.Respond(w, struct{}{}, s.Service.UpdateRender(request.Enabled, request.Endpoint, request.Token))
	})
	mux.HandleFunc("GET "+httpapi.Prefix+"/core/render/status", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		response.Respond(w, s.Service.RenderStatus(r.Context()), nil)
	})
	mux.HandleFunc("POST "+httpapi.Prefix+"/core/render/test", func(w http.ResponseWriter, r *http.Request) {
		var request struct{}
		if err := response.DecodeOptional(r, &request); err != nil {
			response.Respond(w, nil, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		response.Respond(w, s.Service.TestRender(r.Context()), nil)
	})
}
