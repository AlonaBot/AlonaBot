package preferences

import (
	"net/http"

	"github.com/AlonaBot/AlonaBot/internal/api/internal/response"
	coreprefs "github.com/AlonaBot/AlonaBot/internal/core/preferences"
	"github.com/AlonaBot/AlonaBot/internal/shared/httpapi"
)

// Register 注册 Core 设置、下载来源与全局拒绝名单的管理入口。
func (s *Handler) Register(mux *http.ServeMux) {
	s.githubRoutes(mux)
	s.renderRoutes(mux)

	mux.HandleFunc("GET "+httpapi.Prefix+"/core/settings/corrections", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		response.Respond(w, s.Service.SettingsCorrections(), nil)
	})

	mux.HandleFunc("POST "+httpapi.Prefix+"/core/settings/prune", func(w http.ResponseWriter, r *http.Request) {
		response.Respond(w, struct{}{}, s.Service.PruneSettings())
	})

	mux.HandleFunc("GET "+httpapi.Prefix+"/core/default-locale", func(w http.ResponseWriter, r *http.Request) {
		response.Respond(w, struct {
			Locale string `json:"default_locale"`
		}{s.Service.DefaultLocale()}, nil)
	})
	mux.HandleFunc("PUT "+httpapi.Prefix+"/core/default-locale", func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Locale *string `json:"default_locale"`
		}
		if err := response.Decode(r, &request); err != nil {
			response.Respond(w, nil, err)
			return
		}
		response.Respond(w, struct{}{}, s.Service.UpdateDefaultLocale(request.Locale))
	})

	mux.HandleFunc("GET "+httpapi.Prefix+"/core/downloads", func(w http.ResponseWriter, r *http.Request) {
		response.Respond(w, s.Service.Downloads(), nil)
	})
	mux.HandleFunc("PUT "+httpapi.Prefix+"/core/downloads", func(w http.ResponseWriter, r *http.Request) {
		var request coreprefs.DownloadSettings
		if err := response.Decode(r, &request); err != nil {
			response.Respond(w, nil, err)
			return
		}
		response.Respond(w, struct{}{}, s.Service.UpdateDownloads(request))
	})

	mux.HandleFunc("GET "+httpapi.Prefix+"/core/denies", func(w http.ResponseWriter, r *http.Request) {
		denies, err := s.Service.Denies(r.Context())
		response.Respond(w, denies, err)
	})
	for _, method := range []string{"PUT", "DELETE"} {
		mux.HandleFunc(method+" "+httpapi.Prefix+"/core/denies", func(w http.ResponseWriter, r *http.Request) {
			var request coreprefs.GlobalDenies
			if err := response.Decode(r, &request); err != nil {
				response.Respond(w, nil, err)
				return
			}
			response.Respond(w, struct{}{}, s.Service.UpdateDenies(r.Context(), request, method == "DELETE"))
		})
	}
}
