package configuration

import (
	"fmt"
	"log/slog"
	"net/http"

	"github.com/AlonaBot/AlonaBot/internal/api/internal/response"
	"github.com/AlonaBot/AlonaBot/internal/core/auth"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/shared/httpapi"
)

// SecretRoutes 登记秘密原值的读取入口，以及是否每次读取都要提交管理令牌的开关。
func (s *HTTPHandler) SecretRoutes(mux *http.ServeMux, authentication *auth.Auth) {
	mux.HandleFunc("GET "+httpapi.Prefix+"/core/secret-reveal", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		response.Respond(w, map[string]bool{"direct": s.Settings.Settings().DirectSecretReveal}, nil)
	})
	mux.HandleFunc("PUT "+httpapi.Prefix+"/core/secret-reveal", func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Direct *bool  `json:"direct"`
			Token  string `json:"token"`
		}
		if err := response.Decode(r, &request); err != nil {
			response.Respond(w, nil, err)
			return
		}
		if request.Direct == nil {
			response.Respond(w, nil, problem.Invalid("direct is required"))
			return
		}
		// 开启后仅凭已登录的会话即可读取全部秘密，因此开启本身需要管理令牌；关闭只会收紧权限。
		if *request.Direct && !authentication.Reauthenticate(r, request.Token) {
			response.Respond(w, nil, problem.Denied("secret reauthentication failed"))
			return
		}

		err := s.Settings.Update(func(doc *settings.Document) error {
			return doc.Set([]string{"direct_secret_reveal"}, *request.Direct)
		})
		direct := s.Settings.Settings().DirectSecretReveal
		if err == nil {
			slog.Info(fmt.Sprintf("Set direct secret reveal to %t through the management API", direct), "direct", direct)
		}
		response.Respond(w, map[string]bool{"direct": direct}, err)
	})

	// 先完成二次认证，再查询实例归属与密钥。
	register := func(path string, reveal http.HandlerFunc) {
		mux.HandleFunc("POST "+httpapi.Prefix+path, func(w http.ResponseWriter, r *http.Request) {
			var request struct {
				Token string `json:"token"`
			}
			if err := response.DecodeOptional(r, &request); err != nil {
				response.Respond(w, nil, err)
				return
			}
			if !s.Settings.Settings().DirectSecretReveal && !authentication.Reauthenticate(r, request.Token) {
				response.Respond(w, nil, problem.Denied("secret reauthentication failed"))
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
	w.Header().Set("Cache-Control", "no-store")
	response.Respond(w, struct {
		Value string `json:"value"`
	}{value}, err)
}
