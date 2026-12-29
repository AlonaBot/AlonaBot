package configuration

import (
	"fmt"
	"log/slog"
	"net/http"

	"github.com/AlonaBot/AlonaBot/internal/api/internal/response"
	"github.com/AlonaBot/AlonaBot/internal/shared/httpapi"
)

// secretRoutes 在统一管理认证与 CSRF 校验后，按请求位置读取单个秘密原值。
func (s *HTTPHandler) secretRoutes(mux *http.ServeMux) {
	register := func(path string, reveal http.HandlerFunc) {
		mux.HandleFunc("POST "+httpapi.Prefix+path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			if err := response.DecodeOptional(r, &struct{}{}); err != nil {
				response.Respond(w, nil, err)
				return
			}
			reveal(w, r)
		})
	}
	register("/secrets/{plugin}/{path}/reveal", func(w http.ResponseWriter, r *http.Request) {
		plugin, path := r.PathValue("plugin"), r.PathValue("path")
		respondSecret(w, func() (string, error) { return s.Config.Reveal(r.Context(), plugin, path) },
			fmt.Sprintf("Revealed the secret at %s for component %s through the management API", path, plugin), "plugin_id", plugin, "path", path)
	})
	register("/instances/{id}/secrets/{path}/reveal", func(w http.ResponseWriter, r *http.Request) {
		instanceID, path := r.PathValue("id"), r.PathValue("path")
		s.InstanceLock.Lock()
		defer s.InstanceLock.Unlock()
		owner, adapterID, err := s.InstanceEditor.InstanceConfigOwner(r.Context(), instanceID)
		if err != nil {
			response.Respond(w, nil, err)
			return
		}
		respondSecret(w, func() (string, error) {
			return s.InstanceEditor.RevealInstance(r.Context(), owner, adapterID, instanceID, path)
		},
			fmt.Sprintf("Revealed the secret at %s for adapter instance %s through the management API", path, instanceID), "adapter_id", adapterID, "instance_id", instanceID, "path", path)
	})
	register("/core/render/token/reveal", func(w http.ResponseWriter, r *http.Request) {
		respondSecret(w, s.Settings.RenderTokenSource,
			"Revealed the render service token through the management API")
	})
	register("/core/github/token/reveal", func(w http.ResponseWriter, r *http.Request) {
		respondSecret(w, s.Settings.GitHubTokenSource,
			"Revealed the GitHub API token through the management API")
	})
}

// respondSecret 返回秘密原值，成功时只记录读取位置。
func respondSecret(w http.ResponseWriter, read func() (string, error), message string, attributes ...any) {
	value, err := read()
	if err == nil {
		slog.Info(message, attributes...)
	}
	response.Respond(w, struct {
		Value string `json:"value"`
	}{value}, err)
}
