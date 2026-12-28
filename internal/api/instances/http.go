// Package instances 提供 Adapter 实例的管理入口。
package instances

import (
	"encoding/json"
	"net/http"

	"github.com/AlonaBot/AlonaBot/internal/api/internal/response"
	"github.com/AlonaBot/AlonaBot/internal/shared/adminapi"
)

// RegisterLifecycle 注册 Adapter 实例的创建、启动、停止和删除操作。
func (s *Handler) RegisterLifecycle(mux *http.ServeMux) {
	mux.HandleFunc("POST "+adminapi.Prefix+"/instances", func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			PackageID  string          `json:"package_id"`
			InstanceID string          `json:"instance_id"`
			Config     json.RawMessage `json:"config"`
			Confirm    bool            `json:"confirm"`
		}
		if err := response.Decode(r, &request); err != nil {
			response.Respond(w, nil, err)
			return
		}
		response.Respond(w, struct{}{}, s.InstanceEditor.CreateInstance(r.Context(), request.PackageID, request.InstanceID, request.Config, request.Confirm))
	})

	mux.HandleFunc("POST "+adminapi.Prefix+"/instances/{id}/start", func(w http.ResponseWriter, r *http.Request) {
		response.Respond(w, struct{}{}, s.InstanceEditor.StartInstance(r.Context(), r.PathValue("id")))
	})
	mux.HandleFunc("POST "+adminapi.Prefix+"/instances/{id}/stop", func(w http.ResponseWriter, r *http.Request) {
		response.Respond(w, struct{}{}, s.InstanceEditor.StopInstance(r.Context(), r.PathValue("id")))
	})
	mux.HandleFunc("DELETE "+adminapi.Prefix+"/instances/{id}", func(w http.ResponseWriter, r *http.Request) {
		response.Respond(w, struct{}{}, s.InstanceEditor.DeleteInstance(r.Context(), r.PathValue("id")))
	})
}
