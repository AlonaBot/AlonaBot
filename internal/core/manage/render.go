package manage

import (
	"encoding/json"
	"net/http"

	"github.com/AlonaBot/AlonaBot/internal/configenv"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
)

// renderRoutes 登记渲染设置的管理入口，凭据只返回设置状态。
func (s *Service) renderRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v2/core/render", func(w http.ResponseWriter, r *http.Request) {
		endpoint, token := s.opt.Settings.RenderSettings()
		w.Header().Set("Cache-Control", "no-store")
		respond(w, struct {
			Endpoint string          `json:"endpoint"`
			Token    map[string]bool `json:"token"`
		}{endpoint, secretState(token)}, nil)
	})
	mux.HandleFunc("PUT /api/v2/core/render", func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Endpoint *string         `json:"endpoint"`
			Token    json.RawMessage `json:"token"`
		}
		if err := decode(r, &request); err != nil {
			respond(w, nil, err)
			return
		}
		respond(w, struct{}{}, s.updateRender(request.Endpoint, request.Token))
	})
}

// updateRender 保存指定的渲染设置，省略 token 时保留，显式 null 时删除。
func (s *Service) updateRender(endpoint *string, rawToken json.RawMessage) error {
	// 1. 校验本次提供的环境变量引用和运行地址。
	if endpoint != nil {
		expanded, err := configenv.Expand(*endpoint)
		if err != nil {
			return err
		}
		if err := settings.ValidateRenderEndpoint(expanded.(string)); err != nil {
			return invalid(err.Error())
		}
	}
	var token *string
	if rawToken != nil {
		if err := json.Unmarshal(rawToken, &token); err != nil {
			return invalid("render.token must be a string or null")
		}
		if token != nil {
			if _, err := configenv.Expand(*token); err != nil {
				return err
			}
		}
	}

	// 2. 通过设置发布路径持久化原文，下一次渲染即可读取。
	return s.opt.Settings.Update(func(doc *settings.Document) error {
		if endpoint != nil {
			if err := doc.Set([]string{"render", "endpoint"}, *endpoint); err != nil {
				return err
			}
		}
		if rawToken != nil {
			key := []string{"render", "token"}
			if token == nil {
				return doc.Delete(key)
			}
			return doc.Set(key, *token)
		}
		return nil
	})
}
