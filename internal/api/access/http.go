// Package access 提供权限策略和管理员名单的管理入口。
package access

import (
	"net/http"

	"github.com/AlonaBot/AlonaBot/internal/api/internal/response"
	"github.com/AlonaBot/AlonaBot/internal/shared/adminapi"
)

// RegisterAdmins 注册 Core Admin 列表与增删操作。
func (s *Handler) RegisterAdmins(mux *http.ServeMux) {
	mux.HandleFunc("GET "+adminapi.Prefix+"/admins", func(w http.ResponseWriter, r *http.Request) { response.Respond(w, s.Admins.Admins(r.Context()), nil) })
	for _, action := range []string{"add", "remove"} {
		mux.HandleFunc("POST "+adminapi.Prefix+"/admins/"+action, func(w http.ResponseWriter, r *http.Request) {
			var request struct {
				User string `json:"user"`
			}
			if err := response.Decode(r, &request); err != nil {
				response.Respond(w, nil, err)
				return
			}
			var err error
			if action == "add" {
				err = s.Admins.AddAdmin(r.Context(), request.User)
			} else {
				err = s.Admins.RemoveAdmin(r.Context(), request.User)
			}
			response.Respond(w, struct{}{}, err)
		})
	}
}
