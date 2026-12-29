// Package profiles 分别通过 [HTTPHandler] 和 [RPCHandler] 处理配置文件的编辑与会话绑定。
package profiles

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/message"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	reply "github.com/AlonaBot/AlonaBot/internal/api/internal/response"
	"github.com/AlonaBot/AlonaBot/internal/core/config/apply"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/profile"
	"github.com/AlonaBot/AlonaBot/internal/core/tool/policies"
	"github.com/AlonaBot/AlonaBot/internal/shared/httpapi"
)

// Register 注册配置文件管理入口，并与安装和实例管理共用锁顺序。
func (s *HTTPHandler) Register(mux *http.ServeMux) {
	register := func(pattern string, action func(*profile.Service, http.ResponseWriter, *http.Request)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			// 与卸载保持 catalog → instances → 包锁的顺序，覆盖读取与写入整个操作。
			s.CatalogLock.Lock()
			defer s.CatalogLock.Unlock()
			s.InstanceLock.Lock()
			defer s.InstanceLock.Unlock()
			id := r.PathValue("plugin_id")
			if id != "" {
				unlock := s.Locks.Lock(id)
				defer unlock()
			}

			profiles, err := s.ProfilesEditor.Profiles(r.Context(), id)
			if err != nil {
				reply.Respond(w, nil, err)
				return
			}

			action(profiles, w, r)
			if r.Method != http.MethodGet && s.CommandsChanged != nil {
				s.CommandsChanged()
			}
		})
	}

	register("GET "+httpapi.Prefix+"/profiles", func(p *profile.Service, w http.ResponseWriter, r *http.Request) {
		result, err := p.List(r.Context())
		reply.Respond(w, result, err)
	})

	register("POST "+httpapi.Prefix+"/profiles", func(p *profile.Service, w http.ResponseWriter, r *http.Request) {
		var request struct {
			Name     string `json:"name"`
			Color    string `json:"color"`
			CopyFrom string `json:"copy_from"`
		}
		if err := reply.Decode(r, &request); err != nil {
			reply.Respond(w, nil, err)
			return
		}
		var result profile.Profile
		err := s.ProfilesEditor.ChangeProfileOverrides(r.Context(), p, "", func() error {
			var err error
			result, err = p.Create(r.Context(), request.Name, request.Color, request.CopyFrom)
			return err
		})
		reply.Respond(w, struct {
			ID string `json:"id"`
		}{result.ID}, err)
	})

	register("PATCH "+httpapi.Prefix+"/profiles/{id}", func(p *profile.Service, w http.ResponseWriter, r *http.Request) {
		var request struct {
			Name  *string `json:"name"`
			Color *string `json:"color"`
		}
		if err := reply.Decode(r, &request); err != nil {
			reply.Respond(w, nil, err)
			return
		}
		reply.Respond(w, struct{}{}, p.Rename(r.Context(), r.PathValue("id"), request.Name, request.Color))
	})

	register("DELETE "+httpapi.Prefix+"/profiles/{id}", func(p *profile.Service, w http.ResponseWriter, r *http.Request) {
		reply.Respond(w, struct{}{}, s.ProfilesEditor.ChangeProfileOverrides(r.Context(), p, "", func() error { return p.Delete(r.Context(), r.PathValue("id")) }))
	})

	register("GET "+httpapi.Prefix+"/profiles/{id}/session-access", func(p *profile.Service, w http.ResponseWriter, r *http.Request) {
		result, err := p.SessionAccess(r.Context(), r.PathValue("id"))
		reply.Respond(w, result, err)
	})

	register("PUT "+httpapi.Prefix+"/profiles/{id}/session-access", func(p *profile.Service, w http.ResponseWriter, r *http.Request) {
		var request profile.SessionAccess
		if err := reply.Decode(r, &request); err != nil {
			reply.Respond(w, nil, err)
			return
		}
		reply.Respond(w, struct{}{}, p.PutSessionAccess(r.Context(), r.PathValue("id"), request))
	})

	profileAssignmentRoutes(register)
	s.profileOverrideRoutes(register)
	s.pluginPresetRoutes(register)
	mux.HandleFunc("PUT "+httpapi.Prefix+"/profiles/"+profile.Default+"/tools", s.putDefaultProfileTools)
}

// pluginPresetRoutes 注册组件级独立配置方案的增删改查与失效清理入口。
func (s *HTTPHandler) pluginPresetRoutes(register func(string, func(*profile.Service, http.ResponseWriter, *http.Request))) {
	register("GET "+httpapi.Prefix+"/presets", func(p *profile.Service, w http.ResponseWriter, _ *http.Request) {
		reply.Respond(w, p.AllPresets(), nil)
	})

	register("GET "+httpapi.Prefix+"/plugins/{plugin_id}/presets", func(p *profile.Service, w http.ResponseWriter, r *http.Request) {
		result, err := p.Presets(r.PathValue("plugin_id"))
		reply.Respond(w, result, err)
	})

	register("POST "+httpapi.Prefix+"/plugins/{plugin_id}/presets", func(p *profile.Service, w http.ResponseWriter, r *http.Request) {
		pluginID := r.PathValue("plugin_id")
		if s.Projection.CodeConfig(pluginID) != nil {
			reply.Respond(w, nil, apply.ErrCodeComponentConfig)
			return
		}
		var request struct {
			Name      string                     `json:"name"`
			CopyFrom  string                     `json:"copy_from"`
			Overrides map[string]json.RawMessage `json:"overrides"`
		}
		if err := reply.Decode(r, &request); err != nil {
			reply.Respond(w, nil, err)
			return
		}
		var created profile.Preset
		err := s.ProfilesEditor.ChangeProfileOverrides(r.Context(), p, pluginID, func() error {
			var err error
			created, err = p.CreatePreset(r.Context(), pluginID, request.Name, request.CopyFrom, request.Overrides)
			return err
		})
		reply.Respond(w, struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		}{ID: created.ID, Name: created.Name}, err)
	})

	register("PATCH "+httpapi.Prefix+"/plugins/{plugin_id}/presets/{preset_id}", func(p *profile.Service, w http.ResponseWriter, r *http.Request) {
		pluginID := r.PathValue("plugin_id")
		if s.Projection.CodeConfig(pluginID) != nil {
			reply.Respond(w, nil, apply.ErrCodeComponentConfig)
			return
		}
		var request profile.PresetPatch
		if err := reply.Decode(r, &request); err != nil {
			reply.Respond(w, nil, err)
			return
		}
		err := s.ProfilesEditor.ChangeProfileOverrides(r.Context(), p, pluginID, func() error {
			return p.UpdatePreset(r.Context(), pluginID, r.PathValue("preset_id"), request)
		})
		reply.Respond(w, struct{}{}, err)
	})

	register("DELETE "+httpapi.Prefix+"/plugins/{plugin_id}/presets/{preset_id}", func(p *profile.Service, w http.ResponseWriter, r *http.Request) {
		pluginID := r.PathValue("plugin_id")
		if s.Projection.CodeConfig(pluginID) != nil {
			reply.Respond(w, nil, apply.ErrCodeComponentConfig)
			return
		}
		err := s.ProfilesEditor.ChangeProfileOverrides(r.Context(), p, pluginID, func() error {
			return p.DeletePreset(r.Context(), pluginID, r.PathValue("preset_id"))
		})
		reply.Respond(w, struct{}{}, err)
	})

	register("POST "+httpapi.Prefix+"/plugins/{plugin_id}/presets/{preset_id}/prune", func(p *profile.Service, w http.ResponseWriter, r *http.Request) {
		pluginID := r.PathValue("plugin_id")
		if s.Projection.CodeConfig(pluginID) != nil {
			reply.Respond(w, nil, apply.ErrCodeComponentConfig)
			return
		}
		var removed []string
		err := s.ProfilesEditor.ChangeProfileOverrides(r.Context(), p, pluginID, func() error {
			var err error
			removed, err = p.PrunePreset(r.Context(), pluginID, r.PathValue("preset_id"))
			return err
		})
		reply.Respond(w, struct {
			Removed []string `json:"removed"`
		}{Removed: removed}, err)
	})
}

// profileAssignmentRoutes 注册实例和会话的配置文件分配，沿用配置文件管理的请求锁。
func profileAssignmentRoutes(register func(string, func(*profile.Service, http.ResponseWriter, *http.Request))) {
	register("GET "+httpapi.Prefix+"/profiles/assignments", func(p *profile.Service, w http.ResponseWriter, r *http.Request) {
		reply.Respond(w, p.Assignments(), nil)
	})

	register("PUT "+httpapi.Prefix+"/profiles/assignments/instances/{instance}", func(p *profile.Service, w http.ResponseWriter, r *http.Request) {
		var request *struct {
			Profile json.RawMessage `json:"profile"`
		}
		if err := reply.Decode(r, &request); err != nil {
			reply.Respond(w, nil, err)
			return
		}
		var id *string
		if request != nil {
			var err error
			id, err = profileAssignmentID(request.Profile)
			if err != nil {
				reply.Respond(w, nil, err)
				return
			}
		}
		reply.Respond(w, struct{}{}, p.Assign(r.Context(), r.PathValue("instance"), "", id))
	})

	register("PUT "+httpapi.Prefix+"/profiles/assignments/sessions", func(p *profile.Service, w http.ResponseWriter, r *http.Request) {
		var request struct {
			Session string          `json:"session"`
			Profile json.RawMessage `json:"profile"`
		}
		if err := reply.Decode(r, &request); err != nil {
			reply.Respond(w, nil, err)
			return
		}
		instance, _, _, _, err := message.ParseSID(request.Session)
		if err != nil {
			reply.Respond(w, nil, problem.Invalid(err.Error()))
			return
		}
		id, err := profileAssignmentID(request.Profile)
		if err != nil {
			reply.Respond(w, nil, err)
			return
		}
		reply.Respond(w, struct{}{}, p.Assign(r.Context(), instance, request.Session, id))
	})
}

// profileOverrideRoutes 注册配置文件下的插件、平台和工具覆盖入口。
func (s *HTTPHandler) profileOverrideRoutes(register func(string, func(*profile.Service, http.ResponseWriter, *http.Request))) {
	register("GET "+httpapi.Prefix+"/profiles/{id}/plugins", func(p *profile.Service, w http.ResponseWriter, r *http.Request) {
		result, err := p.Plugins(r.PathValue("id"))
		reply.Respond(w, result, err)
	})

	register("PATCH "+httpapi.Prefix+"/profiles/{id}/plugins/{plugin_id}", func(p *profile.Service, w http.ResponseWriter, r *http.Request) {
		var request profile.PluginPatch
		if err := reply.Decode(r, &request); err != nil {
			reply.Respond(w, nil, err)
			return
		}
		id := r.PathValue("plugin_id")
		if len(request.Overrides) != 0 && s.Projection.CodeConfig(id) != nil {
			reply.Respond(w, nil, apply.ErrCodeComponentConfig)
			return
		}
		reply.Respond(w, struct{}{}, s.ProfilesEditor.PatchProfilePlugin(r.Context(), p, r.PathValue("id"), id, request))
	})

	register("POST "+httpapi.Prefix+"/profiles/{id}/plugins/{plugin_id}/prune", func(p *profile.Service, w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("plugin_id")
		if s.Projection.CodeConfig(id) != nil {
			reply.Respond(w, nil, apply.ErrCodeComponentConfig)
			return
		}

		var removed []string
		err := s.ProfilesEditor.ChangeProfileOverrides(r.Context(), p, id, func() error {
			var err error
			removed, err = p.Prune(r.Context(), r.PathValue("id"), id)
			return err
		})
		reply.Respond(w, struct {
			Removed []string `json:"removed"`
		}{removed}, err)
	})

	register("GET "+httpapi.Prefix+"/profiles/{id}/platform", func(p *profile.Service, w http.ResponseWriter, r *http.Request) {
		result, err := p.Platform(r.PathValue("id"))
		reply.Respond(w, result, err)
	})

	register("PUT "+httpapi.Prefix+"/profiles/{id}/platform", func(p *profile.Service, w http.ResponseWriter, r *http.Request) {
		var request profile.Platform
		if err := reply.Decode(r, &request); err != nil {
			reply.Respond(w, nil, err)
			return
		}
		reply.Respond(w, struct{}{}, p.PutPlatform(r.Context(), r.PathValue("id"), request))
	})

	register("GET "+httpapi.Prefix+"/profiles/{id}/tools", func(p *profile.Service, w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if id == profile.Default {
			result, err := s.ProfilesEditor.DefaultProfileTools(r.Context())
			reply.Respond(w, result, err)
			return
		}

		result, err := p.Tools(id)
		reply.Respond(w, result, err)
	})

	register("PUT "+httpapi.Prefix+"/profiles/{id}/tools", func(p *profile.Service, w http.ResponseWriter, r *http.Request) {
		var request profile.ToolPolicies
		if err := reply.Decode(r, &request); err != nil {
			reply.Respond(w, nil, err)
			return
		}
		reply.Respond(w, struct{}{}, p.PutTools(r.Context(), r.PathValue("id"), request))
	})
}

// putDefaultProfileTools 转换默认配置文件的条目身份，再沿用全局批量写入。
func (s *HTTPHandler) putDefaultProfileTools(w http.ResponseWriter, r *http.Request) {
	// 1. 默认配置文件按全局键写入，同一键只接受一种策略。
	var request profile.ToolPolicies
	if err := reply.Decode(r, &request); err != nil {
		reply.Respond(w, nil, err)
		return
	}
	if request.Items == nil {
		reply.Respond(w, nil, problem.Invalid("items array is required"))
		return
	}

	type policyKey struct{ pluginID, name string }
	seen := make(map[policyKey]string, len(request.Items))
	items := make([]policies.Update, 0, len(request.Items))
	for _, item := range request.Items {
		if (item.Tool == "") == (item.Operation == nil) {
			reply.Respond(w, nil, problem.Invalid("exactly one tool or operation is required"))
			return
		}

		var key policyKey
		if item.Operation != nil {
			key = policyKey{item.Operation.PluginID, item.Operation.Name}
		} else {
			pluginID, name, ok := strings.Cut(item.Tool, "/")
			if !ok || !validate.IsServiceName(name) {
				reply.Respond(w, nil, problem.Invalid("invalid tool name"))
				return
			}
			key = policyKey{pluginID, name}
		}
		if previous, ok := seen[key]; ok && previous != item.Policy {
			reply.Respond(w, nil, problem.Invalid("conflicting policies for "+key.pluginID+"/"+key.name))
			return
		}

		seen[key] = item.Policy
		policyValue := item.Policy
		items = append(items, policies.Update{PluginID: key.pluginID, Service: key.name, Policy: &policyValue})
	}

	// 2. 全局入口负责加锁、查找目录与写入事务。
	reply.Respond(w, struct{}{}, s.ToolPolicies.Put(r.Context(), items, true))
}

// profileAssignmentID 解析指定的配置文件 ID，JSON null 清除指定。
func profileAssignmentID(raw json.RawMessage) (*string, error) {
	if len(raw) == 0 {
		return nil, problem.Invalid("profile is required")
	}
	var id *string
	if err := json.Unmarshal(raw, &id); err != nil {
		return nil, problem.Invalid("profile must be a string or null")
	}
	return id, nil
}
