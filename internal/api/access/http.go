// Package access 提供权限策略、管理员名单与全局拒绝名单的管理入口。
package access

import (
	"net/http"

	"github.com/AlonaBot/AlonaBot/internal/api/internal/response"
	"github.com/AlonaBot/AlonaBot/internal/core/policy/operators"
	"github.com/AlonaBot/AlonaBot/internal/shared/httpapi"
)

// RegisterAdmins 注册 Core Admin 列表与增删操作。
func (s *Handler) RegisterAdmins(mux *http.ServeMux) {
	mux.HandleFunc("GET "+httpapi.Prefix+"/admins", func(w http.ResponseWriter, r *http.Request) { response.Respond(w, s.Admins.Admins(r.Context()), nil) })
	for _, action := range []string{"add", "remove"} {
		mux.HandleFunc("POST "+httpapi.Prefix+"/admins/"+action, func(w http.ResponseWriter, r *http.Request) {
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

// RegisterDenies 注册全局拒绝名单的读取、替换与移除入口。
func (s *Handler) RegisterDenies(mux *http.ServeMux) {
	mux.HandleFunc("GET "+httpapi.Prefix+"/core/denies", func(w http.ResponseWriter, r *http.Request) {
		denies, err := s.Admins.Denies(r.Context())
		response.Respond(w, denies, err)
	})
	for _, method := range []string{"PUT", "DELETE"} {
		mux.HandleFunc(method+" "+httpapi.Prefix+"/core/denies", func(w http.ResponseWriter, r *http.Request) {
			var request operators.GlobalDenies
			if err := response.Decode(r, &request); err != nil {
				response.Respond(w, nil, err)
				return
			}
			response.Respond(w, struct{}{}, s.Admins.UpdateDenies(r.Context(), request, method == "DELETE"))
		})
	}
}
