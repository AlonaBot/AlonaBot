package manage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/adminapi"
	"github.com/AlonaBot/AlonaBot/internal/core/policy"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"google.golang.org/protobuf/encoding/protojson"
)

type instanceAccess struct {
	All       bool     `json:"all"`
	Instances []string `json:"instances"`
}

// accessRoutes 注册组件的 Adapter 实例访问权限读取与更新入口。
func (s *Service) accessRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+adminapi.Prefix+"/plugins/{id}/allowed-instances", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if _, err := s.installed(r.Context(), id); err != nil {
			respond(w, nil, err)
			return
		}

		all, instances, err := s.opt.Store.Component.AdapterInstanceAccess(r.Context(), id)
		if instances == nil {
			instances = []string{}
		}
		respond(w, instanceAccess{all, instances}, err)
	})

	mux.HandleFunc("PUT "+adminapi.Prefix+"/plugins/{id}/allowed-instances", func(w http.ResponseWriter, r *http.Request) {
		request := instanceAccess{All: true}
		if err := decode(r, &request); err != nil {
			respond(w, nil, err)
			return
		}
		for _, id := range request.Instances {
			if len(id) > validate.MaxPluginIDLen || !instanceName.MatchString(id) {
				respond(w, nil, invalid("invalid adapter instance name"))
				return
			}
		}

		id := r.PathValue("id")
		unlock := s.lock(id)
		defer unlock()
		_, err := s.installed(r.Context(), id)
		if err == nil {
			err = s.opt.Store.Component.SetAdapterInstanceAccess(r.Context(), id, request.All, request.Instances)
		}

		if err == nil && s.opt.Router != nil {
			s.opt.Router.CommandsChanged()
		}
		respond(w, struct{}{}, err)
	})
}

// commandScope 沿用策略的三层作用域，HTTP 用稳定字符串表示层级。
type commandScope struct {
	Kind    string   `json:"kind"`
	Group   []string `json:"group,omitempty"`
	RouteID string   `json:"route_id,omitempty"`
}
type commandOverride struct {
	Scope       commandScope `json:"scope"`
	Permissions []string     `json:"permissions"`
	Enabled     *bool        `json:"enabled"`
}
type commandBatchOverride struct {
	PluginID string `json:"plugin_id"`
	commandOverride
}
type invalidCommandName struct {
	RouteID string   `json:"route_id"`
	Name    []string `json:"name"`
	Reason  string   `json:"reason"`
}
type commandPolicy struct {
	RouteID             string               `json:"route_id"`
	Match               string               `json:"match"`
	Regex               string               `json:"regex,omitempty"`
	Patterns            []string             `json:"patterns,omitempty"`
	IgnoreCase          bool                 `json:"ignore_case,omitempty"`
	Descriptions        map[string]string    `json:"descriptions,omitempty"`
	Enabled             bool                 `json:"enabled"`
	DynamicAvailability bool                 `json:"dynamic_availability"`
	DeclaredPermission  permissionTree       `json:"declared_permission"`
	EffectivePermission permissionTree       `json:"effective_permission"`
	DeclaredNames       [][]string           `json:"declared_names"`
	EffectiveNames      [][]string           `json:"effective_names"`
	HasNamesOverride    bool                 `json:"has_names_override"`
	InvalidNames        []invalidCommandName `json:"invalid_names"`
}
type commandReference struct {
	PluginID string `json:"plugin_id"`
	RouteID  string `json:"route_id"`
}
type commandShadow struct {
	Path     []string           `json:"path"`
	Winner   commandReference   `json:"winner"`
	Shadowed []commandReference `json:"shadowed"`
}
type pluginPolicies struct {
	DefaultLocale string               `json:"default_locale,omitempty"`
	Overrides     []commandOverride    `json:"overrides"`
	Commands      []commandPolicy      `json:"commands"`
	Shadows       []commandShadow      `json:"shadows"`
	InvalidNames  []invalidCommandName `json:"invalid_names"`
}

// policyRoutes 注册组件命令策略与命名空间的管理入口。
func (s *Service) policyRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+adminapi.Prefix+"/plugins/{id}/policies", func(w http.ResponseWriter, r *http.Request) {
		result, err := s.readPolicies(r.Context(), r.PathValue("id"))
		respondCached(w, r, result, err)
	})

	mux.HandleFunc("GET "+adminapi.Prefix+"/commands/policies", func(w http.ResponseWriter, r *http.Request) {
		plugins, err := s.readAllPolicies(r.Context())
		respondCached(w, r, struct {
			Plugins map[string]pluginPolicies `json:"plugins"`
		}{plugins}, err)
	})

	mux.HandleFunc("PUT "+adminapi.Prefix+"/commands/policies", func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Items *[]json.RawMessage `json:"items"`
		}
		if err := decode(r, &request); err != nil {
			respond(w, nil, err)
			return
		}
		if request.Items == nil {
			respond(w, nil, invalid("items array is required"))
			return
		}

		items := make([]commandBatchOverride, 0, len(*request.Items))
		for index, raw := range *request.Items {
			var item commandBatchOverride
			decoder := json.NewDecoder(bytes.NewReader(raw))
			decoder.DisallowUnknownFields()
			if err := decoder.Decode(&item); err != nil {
				respond(w, nil, invalid(fmt.Sprintf("items[%d]: invalid request JSON: %v", index, err)))
				return
			}
			items = append(items, item)
		}
		respond(w, struct{}{}, s.putCommandPolicies(r.Context(), items))
	})

	mux.HandleFunc("PUT "+adminapi.Prefix+"/plugins/{id}/policies", func(w http.ResponseWriter, r *http.Request) {
		var request commandOverride
		if err := decode(r, &request); err != nil {
			respond(w, nil, err)
			return
		}

		scope, err := parseCommandScope(request.Scope)
		if err != nil {
			respond(w, nil, err)
			return
		}

		id := r.PathValue("id")
		unlock := s.lock(id)
		defer unlock()
		_, err = s.installed(r.Context(), id)
		if err == nil {
			err = s.opt.Policy.SetOverride(r.Context(), id, scope, policy.Override{Permissions: request.Permissions, Enabled: request.Enabled})
		}
		respond(w, struct{}{}, err)
	})

	for _, method := range []string{"PUT", "DELETE"} {
		mux.HandleFunc(method+" "+adminapi.Prefix+"/plugins/{id}/commands/{route_id}/names", func(w http.ResponseWriter, r *http.Request) {
			var request struct {
				Names [][]string `json:"names"`
			}
			if method == "PUT" {
				if err := decode(r, &request); err != nil {
					respond(w, nil, err)
					return
				}
			}

			id, routeID := r.PathValue("id"), r.PathValue("route_id")
			unlock := s.lock(id)
			defer unlock()
			routes, err := s.commandRoutes(r.Context(), id)
			if err == nil {
				if method == "PUT" {
					err = s.opt.Policy.SetCommandNames(r.Context(), id, routeID, request.Names, routes)
				} else {
					index := slices.IndexFunc(routes, func(route *pb.RouteDescriptor) bool { return route.GetRouteId() == routeID })
					if index >= 0 && (routes[index].GetKind() != pb.RouteKind_ROUTE_KIND_COMMAND || routes[index].GetCommand().GetMatch() != pb.CommandMatch_COMMAND_MATCH_PATH) {
						err = invalid("route is not a registered path command: " + routeID)
					} else {
						err = s.opt.Policy.DeleteCommandNames(r.Context(), id, routeID)
					}
				}
			}
			respond(w, struct{}{}, err)
		})
	}
}

// parseCommandScope 将管理 API 作用域转换为策略服务使用的强类型作用域。
func parseCommandScope(input commandScope) (policy.Scope, error) {
	scope := policy.Scope{Group: input.Group, RouteID: input.RouteID}
	switch input.Kind {
	case "plugin":
		scope.Kind = policy.ScopePlugin
	case "group":
		scope.Kind = policy.ScopeGroup
	case "route":
		scope.Kind = policy.ScopeRoute
	default:
		return policy.Scope{}, invalid("unknown command scope kind")
	}
	return scope, nil
}

// putCommandPolicies 按目录锁在前、组件锁按 ID 排序的顺序原子提交多条命令策略覆盖。
func (s *Service) putCommandPolicies(ctx context.Context, items []commandBatchOverride) error {
	s.catalog.Lock()
	defer s.catalog.Unlock()

	ids := make([]string, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.PluginID)
	}
	slices.Sort(ids)
	for _, id := range slices.Compact(ids) {
		unlock := s.lock(id)
		defer unlock()
	}

	updates := make([]policy.PluginOverride, 0, len(items))
	for index, item := range items {
		if _, err := s.installed(ctx, item.PluginID); err != nil {
			var detail *validate.Error
			errors.As(failure(err), &detail)
			code := detail.Code
			if code == pb.ErrorCode_ERROR_CODE_NOT_FOUND || code == pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION {
				code = pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT
			}
			return &validate.Error{Code: code, Message: fmt.Sprintf("items[%d]: %s", index, detail.Message)}
		}
		scope, err := parseCommandScope(item.Scope)
		if err != nil {
			return invalid(fmt.Sprintf("items[%d]: %s", index, err.Error()))
		}
		updates = append(updates, policy.PluginOverride{
			PluginID: item.PluginID,
			Scope:    scope,
			Override: policy.Override{Permissions: item.Permissions, Enabled: item.Enabled},
		})
	}
	return s.opt.Policy.SetOverrides(ctx, updates)
}

// commandRoutes 从已安装组件的当前路由中筛选命令声明。
func (s *Service) commandRoutes(ctx context.Context, id string) ([]*pb.RouteDescriptor, error) {
	if _, err := s.installed(ctx, id); err != nil {
		return nil, err
	}
	return s.opt.Router.PluginRoutes(id), nil
}

// readAllPolicies 用一次安装查询和一次覆盖查询汇总全部已安装组件的命令策略。
// 路由与命令索引取自 Router 的内存快照，不等待正在重载的组件。
func (s *Service) readAllPolicies(ctx context.Context) (map[string]pluginPolicies, error) {
	// 先取路由快照和策略覆盖，最后按安装列表过滤，避免卸载清理后仍返回空组件。
	index := s.opt.Router.Commands()
	overrides, err := s.opt.Policy.AllCommandOverrides(ctx)
	if err != nil {
		return nil, err
	}
	installs, err := s.opt.Store.Component.Installs(ctx)
	if err != nil {
		return nil, err
	}
	shadows := index.Shadows()
	plugins := make(map[string]pluginPolicies, len(installs))
	for _, in := range installs {
		if in.Uninstalled {
			continue
		}
		policies, err := commandPolicies(in.PluginID, overrides[in.PluginID], index, shadows)
		if err != nil {
			return nil, err
		}
		plugins[in.PluginID] = policies
	}
	return plugins, nil
}

// readPolicies 读取单个组件的命令策略，沿用安装状态检查的错误码。
func (s *Service) readPolicies(ctx context.Context, id string) (pluginPolicies, error) {
	index := s.opt.Router.Commands()
	overrides, err := s.opt.Policy.CommandOverrides(ctx, id)
	if err != nil {
		return pluginPolicies{}, err
	}
	if _, err := s.installed(ctx, id); err != nil {
		return pluginPolicies{}, err
	}
	return commandPolicies(id, overrides, index, index.Shadows())
}

// commandPolicies 汇总命令覆盖、有效名称与冲突，全程只读内存。
func commandPolicies(id string, stored policy.CommandOverrides, index *router.CommandIndex, shadows []router.Shadow) (pluginPolicies, error) {
	plugin := index.Plugin(id)
	result := pluginPolicies{DefaultLocale: plugin.DefaultLocale, Overrides: []commandOverride{}, Commands: []commandPolicy{}, Shadows: []commandShadow{}, InvalidNames: []invalidCommandName{}}

	// 1. 保留所有作用域的显式覆盖，包含当前已无声明的路由。
	overrides, err := stored.List()
	if err != nil {
		return result, err
	}
	for _, entry := range overrides {
		scope := commandScope{Group: entry.Scope.Group, RouteID: entry.Scope.RouteID}
		switch entry.Scope.Kind {
		case policy.ScopePlugin:
			scope.Kind = "plugin"
		case policy.ScopeGroup:
			scope.Kind = "group"
		case policy.ScopeRoute:
			scope.Kind = "route"
		}
		result.Overrides = append(result.Overrides, commandOverride{scope, entry.Override.Permissions, entry.Override.Enabled})
	}

	// 2. 权限复用派发规则，名称与失效诊断读取 Router 的生效索引。
	for _, entry := range index.InvalidNames() {
		if entry.PluginID == id {
			result.InvalidNames = append(result.InvalidNames, invalidCommandName{entry.RouteID, entry.Name, entry.Reason})
		}
	}
	for _, route := range plugin.Routes {
		if route.GetKind() != pb.RouteKind_ROUTE_KIND_COMMAND {
			continue
		}
		enabled, permissions := stored.State(route)
		spec := route.GetCommand()
		view := commandPolicy{
			RouteID:             route.GetRouteId(),
			Match:               commandMatchName(spec.GetMatch()),
			Enabled:             enabled,
			DynamicAvailability: spec.GetDynamicAvailability(),
			DeclaredPermission:  permissionTree{route.GetPermission()},
			EffectivePermission: permissionTree{permissions},
			DeclaredNames:       [][]string{},
			EffectiveNames:      [][]string{},
			InvalidNames:        []invalidCommandName{},
		}
		switch spec.GetMatch() {
		case pb.CommandMatch_COMMAND_MATCH_REGEX:
			view.Regex = spec.GetRegex()
		case pb.CommandMatch_COMMAND_MATCH_KEYWORD, pb.CommandMatch_COMMAND_MATCH_STARTSWITH, pb.CommandMatch_COMMAND_MATCH_ENDSWITH, pb.CommandMatch_COMMAND_MATCH_FULLMATCH:
			view.Patterns = slices.Clone(spec.GetPatterns())
			view.IgnoreCase = spec.GetIgnoreCase()
		}
		view.Descriptions = router.CommandDescriptions(plugin.Messages, result.DefaultLocale, spec.GetPath(), spec.GetDescription())
		_, view.HasNamesOverride = plugin.NameOverrides[view.RouteID]
		if spec.GetMatch() == pb.CommandMatch_COMMAND_MATCH_PATH {
			view.DeclaredNames = append(view.DeclaredNames, spec.GetPath())
			for _, alias := range spec.GetAliases() {
				view.DeclaredNames = append(view.DeclaredNames, alias.GetPath())
			}
			view.EffectiveNames = plugin.EffectiveNames[view.RouteID]
		}
		for _, entry := range result.InvalidNames {
			if entry.RouteID == view.RouteID {
				view.InvalidNames = append(view.InvalidNames, entry)
			}
		}
		result.Commands = append(result.Commands, view)
	}

	// 3. 只返回与该插件有关的跨插件遮蔽关系。
	for _, shadow := range shadows {
		related := shadow.Winner.PluginID == id
		view := commandShadow{Path: shadow.Path, Winner: commandReference{shadow.Winner.PluginID, shadow.Winner.RouteID}, Shadowed: []commandReference{}}
		for _, entry := range shadow.Shadowed {
			related = related || entry.PluginID == id
			view.Shadowed = append(view.Shadowed, commandReference{entry.PluginID, entry.RouteID})
		}
		if related {
			result.Shadows = append(result.Shadows, view)
		}
	}
	return result, nil
}

// commandMatchName 将协议匹配方式转换为管理 API 名称。
func commandMatchName(match pb.CommandMatch) string {
	switch match {
	case pb.CommandMatch_COMMAND_MATCH_PATH:
		return "path"
	case pb.CommandMatch_COMMAND_MATCH_REGEX:
		return "regex"
	case pb.CommandMatch_COMMAND_MATCH_KEYWORD:
		return "keyword"
	case pb.CommandMatch_COMMAND_MATCH_STARTSWITH:
		return "startswith"
	case pb.CommandMatch_COMMAND_MATCH_ENDSWITH:
		return "endswith"
	case pb.CommandMatch_COMMAND_MATCH_FULLMATCH:
		return "fullmatch"
	case pb.CommandMatch_COMMAND_MATCH_RAW:
		return "raw"
	default:
		return ""
	}
}

// permissionTree 用协议字段名保留条件分组。
type permissionTree struct{ root *pb.Permission }

// MarshalJSON 将 oneof 编为对应的单键对象。
func (p permissionTree) MarshalJSON() ([]byte, error) { return protojson.Marshal(p.root) }
