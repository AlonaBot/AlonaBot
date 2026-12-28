package configuration

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/AlonaBot/AlonaBot/internal/api/internal/response"
	"github.com/AlonaBot/AlonaBot/internal/core/config/apply"
	"github.com/AlonaBot/AlonaBot/internal/core/diagnostics"
	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
)

// pluginResources 汇总未卸载组件的表单与全部语言，单个组件失败时保留其他组件的结果。
func (s *HTTPHandler) pluginResources(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	installs, err := s.Store.Component.Installs(ctx)
	if err != nil {
		response.Respond(w, nil, err)
		return
	}
	plugins := make(map[string]apply.PluginResources, len(installs))
	for _, in := range installs {
		if in.Uninstalled {
			continue
		}
		resources, err := s.Config.ReadPluginResources(in)
		if err != nil {
			resources, err = s.Config.RereadPluginResources(ctx, in.PluginID)
			if errors.Is(err, database.ErrNotFound) {
				continue
			}
			if err != nil {
				message := diagnostics.RedactText(diagnostics.OmitURLQueries(err.Error()))
				slog.Error("Core could not read component resources", "plugin_id", in.PluginID, "error", message)
				resources = apply.PluginResources{I18n: map[string]json.RawMessage{}, Messages: map[string]json.RawMessage{}, Error: message}
			}
		}
		plugins[in.PluginID] = resources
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
