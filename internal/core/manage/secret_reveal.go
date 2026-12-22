package manage

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	"github.com/AlonaBot/AlonaBot/internal/core/adminauth"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
)

// secretRoutes 登记秘密原值的读取入口，以及是否每次读取都要提交管理令牌的开关。
func (s *Service) secretRoutes(mux *http.ServeMux, auth *adminauth.Auth) {
	mux.HandleFunc("GET /api/v2/core/secret-reveal", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		respond(w, map[string]bool{"direct": s.opt.Settings.Settings().DirectSecretReveal}, nil)
	})
	mux.HandleFunc("PUT /api/v2/core/secret-reveal", func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Direct *bool  `json:"direct"`
			Token  string `json:"token"`
		}
		if err := decode(r, &request); err != nil {
			respond(w, nil, err)
			return
		}
		if request.Direct == nil {
			respond(w, nil, invalid("direct is required"))
			return
		}
		// 开启后仅凭已登录的会话即可读取全部秘密，因此开启本身需要管理令牌；关闭只会收紧权限。
		if *request.Direct && !auth.Reauthenticate(r, request.Token) {
			respond(w, nil, denied("secret reauthentication failed"))
			return
		}

		err := s.opt.Settings.Update(func(doc *settings.Document) error {
			return doc.Set([]string{"direct_secret_reveal"}, *request.Direct)
		})
		direct := s.opt.Settings.Settings().DirectSecretReveal
		if err == nil {
			slog.Info(fmt.Sprintf("Set direct secret reveal to %t through the management API", direct), "direct", direct)
		}
		respond(w, map[string]bool{"direct": direct}, err)
	})

	mux.HandleFunc("POST /api/v2/secrets/{plugin}/{path}/reveal", func(w http.ResponseWriter, r *http.Request) {
		plugin, path := r.PathValue("plugin"), r.PathValue("path")
		s.respondSecret(w, r, auth, func() (string, error) { return s.reveal(r.Context(), plugin, path) },
			fmt.Sprintf("Revealed the secret at %s for component %s through the management API", path, plugin), "plugin_id", plugin, "path", path)
	})
	mux.HandleFunc("POST /api/v2/adapters/{adapter_id}/instances/{instance_id}/secrets/{path}/reveal", func(w http.ResponseWriter, r *http.Request) {
		adapterID, instanceID, path := r.PathValue("adapter_id"), r.PathValue("instance_id"), r.PathValue("path")
		s.respondSecret(w, r, auth, func() (string, error) { return s.revealInstance(r.Context(), adapterID, instanceID, path) },
			fmt.Sprintf("Revealed the secret at %s for adapter instance %s through the management API", path, instanceID), "adapter_id", adapterID, "instance_id", instanceID, "path", path)
	})
	mux.HandleFunc("POST /api/v2/core/render/token/reveal", func(w http.ResponseWriter, r *http.Request) {
		s.respondSecret(w, r, auth, s.opt.Settings.RenderTokenSource,
			"Revealed the render service token through the management API")
	})
}

// respondSecret 核对读取条件后返回秘密原值，并记录一次读取；日志只含位置。
// 未开启直接查看时，请求须再次提交管理令牌。
func (s *Service) respondSecret(w http.ResponseWriter, r *http.Request, auth *adminauth.Auth, read func() (string, error), message string, attributes ...any) {
	var request struct {
		Token string `json:"token"`
	}
	if err := decodeOptional(r, &request); err != nil {
		respond(w, nil, err)
		return
	}
	if !s.opt.Settings.Settings().DirectSecretReveal && !auth.Reauthenticate(r, request.Token) {
		respond(w, nil, denied("secret reauthentication failed"))
		return
	}

	value, err := read()
	if err == nil {
		slog.Info(message, attributes...)
	}
	w.Header().Set("Cache-Control", "no-store")
	respond(w, struct {
		Value string `json:"value"`
	}{value}, err)
}

// revealInstance 读取账号配置中的秘密原文；环境变量引用保持原样，写回时不会变成展开后的值。
func (s *Service) revealInstance(ctx context.Context, adapterID, instanceID, path string) (string, error) {
	s.instances.Lock()
	defer s.instances.Unlock()
	if s.opt.Settings.CodeInstance(adapterID, instanceID) {
		return "", errCodeInstanceConfig
	}
	owner, err := s.adapterPackage(ctx, adapterID)
	if err != nil {
		return "", err
	}
	schema, err := s.opt.Components.InstanceSchema(ctx, owner)
	if err != nil {
		return "", err
	}
	original, err := s.originalInstance(adapterID, instanceID)
	if err != nil {
		return "", err
	}
	value, parts, err := secretAt(original, path)
	if err != nil {
		return "", err
	}
	text, ok := value.(string)
	if !ok || !declaresSecret(schema, parts) {
		return "", invalid("path does not contain a secret")
	}
	return text, nil
}

// secretAt 按秘密路径定位 JSON 值，同时返回还原后的路径。
// 数组下标单独占一段，~1 和 ~0 分别还原点号和波浪线。
func secretAt(value any, path string) (any, []string, error) {
	parts := strings.Split(path, ".")
	for index, part := range parts {
		part = strings.ReplaceAll(strings.ReplaceAll(part, "~1", "."), "~0", "~")
		parts[index] = part

		switch current := value.(type) {
		case map[string]any:
			value = current[part]
		case []any:
			index, err := strconv.Atoi(part)
			if err != nil || index < 0 || index >= len(current) {
				return nil, nil, invalid("invalid secret path")
			}
			value = current[index]
		default:
			return nil, nil, invalid("invalid secret path")
		}
	}
	return value, parts, nil
}

// declaresSecret 报告 Schema 是否把该位置声明为秘密；声明中的通配段匹配任意数组下标。
func declaresSecret(schema *configschema.Schema, parts []string) bool {
	for _, declared := range schema.SecretPaths() {
		if len(declared) != len(parts) {
			continue
		}
		match := true
		for index, part := range declared {
			if part != "*" && part != parts[index] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}
