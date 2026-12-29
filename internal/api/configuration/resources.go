package configuration

import (
	"encoding/json"
	"net/http"

	"github.com/AlonaBot/AlonaBot/internal/api/internal/response"
	"github.com/AlonaBot/AlonaBot/internal/core/config/apply"
)

// pluginResources 汇总未卸载组件的表单与全部语言，单个组件失败时保留其他组件的结果。
func (s *HTTPHandler) pluginResources(w http.ResponseWriter, r *http.Request) {
	plugins, err := s.Config.AllPluginResources(r.Context())
	if err != nil {
		response.Respond(w, nil, err)
		return
	}
	raw, err := json.Marshal(struct {
		Plugins map[string]apply.PluginResources `json:"plugins"`
	}{plugins})
	if err != nil {
		response.Respond(w, nil, err)
		return
	}
	response.ServeCachedJSON(w, r, raw)
}
