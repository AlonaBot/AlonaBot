package manage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	"github.com/AlonaBot/AlonaBot/contracts/message"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/adminapi"
	"github.com/AlonaBot/AlonaBot/internal/core/config"
	"github.com/AlonaBot/AlonaBot/internal/core/profile"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/core/tool"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

// profiles 在现有目录锁与实例锁内建立管理快照；插件写入还持有相应包锁。
func (s *Service) profiles(ctx context.Context, lockedID string) (*profile.Service, error) {
	return profile.New(ctx, profile.Options{Store: s.opt.Store, Settings: s.opt.Settings, Schema: func(ctx context.Context, id string) (*configschema.Schema, error) {
		if id != lockedID {
			unlock := s.lock(id)
			defer unlock()
		}
		return s.profileSchema(ctx, id)
	}})
}

// profileSchema 读取允许 Profile 覆盖的 Active Schema；代码配置与无声明时返回 nil。
func (s *Service) profileSchema(ctx context.Context, id string) (*configschema.Schema, error) {
	if s.opt.Components.CodeConfig(id) != nil {
		return nil, nil
	}
	return profile.ReadActiveSchema(ctx, s.opt.Store.Component, id, func(ctx context.Context, id, _ string) (*configschema.Schema, error) {
		raw, err := s.configResources(ctx, id)
		if err != nil || len(raw) == 0 {
			return nil, err
		}
		schema, _ := configschema.Parse(raw) // configResources 已校验声明。
		return schema, nil
	})
}

// profileRoutes 注册配置文件管理入口，并与安装和实例管理共用锁顺序。
func (s *Service) profileRoutes(mux *http.ServeMux) {
	register := func(pattern string, action func(*profile.Service, http.ResponseWriter, *http.Request)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			// 与卸载保持 catalog → instances → 包锁的顺序，覆盖读取与写入整个操作。
			s.catalog.Lock()
			defer s.catalog.Unlock()
			s.instances.Lock()
			defer s.instances.Unlock()
			id := r.PathValue("plugin_id")
			if id != "" {
				unlock := s.lock(id)
				defer unlock()
			}

			profiles, err := s.profiles(r.Context(), id)
			if err != nil {
				respond(w, nil, err)
				return
			}

			action(profiles, w, r)
			if r.Method != http.MethodGet && s.opt.Router != nil {
				s.opt.Router.CommandsChanged()
			}
		})
	}

	register("GET "+adminapi.Prefix+"/profiles", func(p *profile.Service, w http.ResponseWriter, r *http.Request) {
		result, err := p.List(r.Context())
		respond(w, result, err)
	})

	register("POST "+adminapi.Prefix+"/profiles", func(p *profile.Service, w http.ResponseWriter, r *http.Request) {
		var request struct {
			Name     string `json:"name"`
			Color    string `json:"color"`
			CopyFrom string `json:"copy_from"`
		}
		if err := decode(r, &request); err != nil {
			respond(w, nil, err)
			return
		}
		var result profile.Profile
		err := s.changeProfileOverrides(r.Context(), p, "", func() error {
			var err error
			result, err = p.Create(r.Context(), request.Name, request.Color, request.CopyFrom)
			return err
		})
		respond(w, struct {
			ID string `json:"id"`
		}{result.ID}, err)
	})

	register("PATCH "+adminapi.Prefix+"/profiles/{id}", func(p *profile.Service, w http.ResponseWriter, r *http.Request) {
		var request struct {
			Name  *string `json:"name"`
			Color *string `json:"color"`
		}
		if err := decode(r, &request); err != nil {
			respond(w, nil, err)
			return
		}
		respond(w, struct{}{}, p.Rename(r.Context(), r.PathValue("id"), request.Name, request.Color))
	})

	register("DELETE "+adminapi.Prefix+"/profiles/{id}", func(p *profile.Service, w http.ResponseWriter, r *http.Request) {
		respond(w, struct{}{}, s.changeProfileOverrides(r.Context(), p, "", func() error { return p.Delete(r.Context(), r.PathValue("id")) }))
	})

	register("GET "+adminapi.Prefix+"/profiles/{id}/session-access", func(p *profile.Service, w http.ResponseWriter, r *http.Request) {
		result, err := p.SessionAccess(r.Context(), r.PathValue("id"))
		respond(w, result, err)
	})

	register("PUT "+adminapi.Prefix+"/profiles/{id}/session-access", func(p *profile.Service, w http.ResponseWriter, r *http.Request) {
		var request profile.SessionAccess
		if err := decode(r, &request); err != nil {
			respond(w, nil, err)
			return
		}
		respond(w, struct{}{}, p.PutSessionAccess(r.Context(), r.PathValue("id"), request))
	})

	profileAssignmentRoutes(register)
	s.profileOverrideRoutes(register)
	mux.HandleFunc("PUT "+adminapi.Prefix+"/profiles/"+profile.Default+"/tools", s.putDefaultProfileTools)
}

// profileAssignmentRoutes 注册实例和会话的配置文件分配，沿用配置文件管理的请求锁。
func profileAssignmentRoutes(register func(string, func(*profile.Service, http.ResponseWriter, *http.Request))) {
	register("GET "+adminapi.Prefix+"/profiles/assignments", func(p *profile.Service, w http.ResponseWriter, r *http.Request) { respond(w, p.Assignments(), nil) })

	register("PUT "+adminapi.Prefix+"/profiles/assignments/instances/{instance}", func(p *profile.Service, w http.ResponseWriter, r *http.Request) {
		var request *struct {
			Profile json.RawMessage `json:"profile"`
		}
		if err := decode(r, &request); err != nil {
			respond(w, nil, err)
			return
		}
		var id *string
		if request != nil {
			var err error
			id, err = profileAssignmentID(request.Profile)
			if err != nil {
				respond(w, nil, err)
				return
			}
		}
		respond(w, struct{}{}, p.Assign(r.Context(), r.PathValue("instance"), "", id))
	})

	register("PUT "+adminapi.Prefix+"/profiles/assignments/sessions", func(p *profile.Service, w http.ResponseWriter, r *http.Request) {
		var request struct {
			Session string          `json:"session"`
			Profile json.RawMessage `json:"profile"`
		}
		if err := decode(r, &request); err != nil {
			respond(w, nil, err)
			return
		}
		instance, _, _, _, err := message.ParseSID(request.Session)
		if err != nil {
			respond(w, nil, invalid(err.Error()))
			return
		}
		id, err := profileAssignmentID(request.Profile)
		if err != nil {
			respond(w, nil, err)
			return
		}
		respond(w, struct{}{}, p.Assign(r.Context(), instance, request.Session, id))
	})
}

// profileOverrideRoutes 注册配置文件下的插件、平台和工具覆盖入口。
func (s *Service) profileOverrideRoutes(register func(string, func(*profile.Service, http.ResponseWriter, *http.Request))) {
	register("GET "+adminapi.Prefix+"/profiles/{id}/plugins", func(p *profile.Service, w http.ResponseWriter, r *http.Request) {
		result, err := p.Plugins(r.PathValue("id"))
		respond(w, result, err)
	})

	register("PATCH "+adminapi.Prefix+"/profiles/{id}/plugins/{plugin_id}", func(p *profile.Service, w http.ResponseWriter, r *http.Request) {
		var request profile.PluginPatch
		if err := decode(r, &request); err != nil {
			respond(w, nil, err)
			return
		}
		id := r.PathValue("plugin_id")
		if len(request.Overrides) != 0 && s.opt.Components.CodeConfig(id) != nil {
			respond(w, nil, errCodeComponentConfig)
			return
		}
		respond(w, struct{}{}, s.patchProfilePlugin(r.Context(), p, r.PathValue("id"), id, request))
	})

	register("POST "+adminapi.Prefix+"/profiles/{id}/plugins/{plugin_id}/prune", func(p *profile.Service, w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("plugin_id")
		if s.opt.Components.CodeConfig(id) != nil {
			respond(w, nil, errCodeComponentConfig)
			return
		}

		var removed []string
		err := s.changeProfileOverrides(r.Context(), p, id, func() error {
			var err error
			removed, err = p.Prune(r.Context(), r.PathValue("id"), id)
			return err
		})
		respond(w, struct {
			Removed []string `json:"removed"`
		}{removed}, err)
	})

	register("GET "+adminapi.Prefix+"/profiles/{id}/platform", func(p *profile.Service, w http.ResponseWriter, r *http.Request) {
		result, err := p.Platform(r.PathValue("id"))
		respond(w, result, err)
	})

	register("PUT "+adminapi.Prefix+"/profiles/{id}/platform", func(p *profile.Service, w http.ResponseWriter, r *http.Request) {
		var request profile.Platform
		if err := decode(r, &request); err != nil {
			respond(w, nil, err)
			return
		}
		respond(w, struct{}{}, p.PutPlatform(r.Context(), r.PathValue("id"), request))
	})

	register("GET "+adminapi.Prefix+"/profiles/{id}/tools", func(p *profile.Service, w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if id == profile.Default {
			result, err := s.defaultProfileTools(r.Context())
			respond(w, result, err)
			return
		}

		result, err := p.Tools(id)
		respond(w, result, err)
	})

	register("PUT "+adminapi.Prefix+"/profiles/{id}/tools", func(p *profile.Service, w http.ResponseWriter, r *http.Request) {
		var request profile.ToolPolicies
		if err := decode(r, &request); err != nil {
			respond(w, nil, err)
			return
		}
		respond(w, struct{}{}, p.PutTools(r.Context(), r.PathValue("id"), request))
	})
}

// putDefaultProfileTools 转换默认配置文件的条目身份，再沿用全局批量写入。
func (s *Service) putDefaultProfileTools(w http.ResponseWriter, r *http.Request) {
	// 1. 默认配置文件按全局键写入，同一键只接受一种策略。
	var request profile.ToolPolicies
	if err := decode(r, &request); err != nil {
		respond(w, nil, err)
		return
	}
	if request.Items == nil {
		respond(w, nil, invalid("items array is required"))
		return
	}

	type policyKey struct{ pluginID, name string }
	seen := make(map[policyKey]string, len(request.Items))
	items := make([]toolPolicyUpdate, 0, len(request.Items))
	for _, item := range request.Items {
		if (item.Tool == "") == (item.Operation == nil) {
			respond(w, nil, invalid("exactly one tool or operation is required"))
			return
		}

		var key policyKey
		if item.Operation != nil {
			key = policyKey{item.Operation.PluginID, item.Operation.Name}
		} else {
			pluginID, name, ok := strings.Cut(item.Tool, "/")
			if !ok || !validate.IsServiceName(name) {
				respond(w, nil, invalid("invalid tool name"))
				return
			}
			key = policyKey{pluginID, name}
		}
		if previous, ok := seen[key]; ok && previous != item.Policy {
			respond(w, nil, invalid("conflicting policies for "+key.pluginID+"/"+key.name))
			return
		}

		seen[key] = item.Policy
		policyValue := item.Policy
		items = append(items, toolPolicyUpdate{PluginID: key.pluginID, Service: key.name, Policy: &policyValue})
	}

	// 2. 全局入口负责加锁、查找目录与写入事务。
	respond(w, struct{}{}, s.putToolPolicies(r.Context(), items, true))
}

// profileAssignmentID 解析指定的配置文件 ID，JSON null 清除指定。
func profileAssignmentID(raw json.RawMessage) (*string, error) {
	if len(raw) == 0 {
		return nil, invalid("profile is required")
	}
	var id *string
	if err := json.Unmarshal(raw, &id); err != nil {
		return nil, invalid("profile must be a string or null")
	}
	return id, nil
}

// RegisterProfiles 将可信调用的配置文件服务接入固定服务分流器，写入复用管理互斥。
func (s *Service) RegisterProfiles(mux *router.Mux) {
	for _, name := range []string{wire.ServiceProfileList, wire.ServiceProfileCurrent, wire.ServiceProfileAssign, wire.ServiceProfileSet, wire.ServiceProfileSetAgent, wire.ServiceProfileCheckAgent, wire.ServiceProfileReplaceField} {
		mux.Handle(name, s.callProfile)
	}
}

// callProfile 执行固定配置文件服务；提交后失败时在同一响应中返回结果载荷和错误。
func (s *Service) callProfile(ctx context.Context, caller router.Caller, in *wire.Inbound) wire.Response {
	// 1. 固定服务使用各自的 Protobuf 载荷，先校验元数据再解码。
	var request proto.Message
	switch in.Target {
	case wire.ServiceProfileList:
		request = &pb.ProfileListRequest{}
	case wire.ServiceProfileCurrent:
		request = &pb.ProfileCurrentRequest{}
	case wire.ServiceProfileAssign:
		request = &pb.ProfileAssignRequest{}
	case wire.ServiceProfileSetAgent:
		request = &wrapperspb.BoolValue{}
	case wire.ServiceProfileCheckAgent:
		request = &wrapperspb.StringValue{}
	case wire.ServiceProfileSet:
		request = &pb.ProfileSetRequest{}
	case wire.ServiceProfileReplaceField:
		request = &pb.ProfileReplaceFieldRequest{}
	}
	fail := func(err error) wire.Response {
		var detail *validate.Error
		if errors.As(err, &detail) {
			return wire.Response{Err: &pb.ErrorInfo{Code: detail.Code, SafeMessage: managementSafeMessage(err, detail)}}
		}
		return wire.Response{Err: &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INTERNAL, SafeMessage: err.Error()}}
	}
	if in.Payload.Encoding != pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF || in.Payload.SchemaID != validate.SchemaID(request) || in.Payload.SchemaVersion != 1 {
		return fail(invalid("invalid profile service payload metadata"))
	}
	if err := proto.Unmarshal(in.Payload.Bytes, request); err != nil {
		return fail(invalid("decode profile service request: " + err.Error()))
	}

	// 2. 会话和管理员身份来自 Core 保留的父附件，不接受插件自报的 Target 或 Actor。
	// replace_field 使用代理签发的请求期凭证；list 保持免 invocation 查询。
	if request, ok := request.(*pb.ProfileReplaceFieldRequest); ok {
		if !s.opt.AdminGrants.Check(request.AdminGrant, caller.PluginID, caller.GenerationID) {
			return fail(denied("profile field replacement requires an active admin page request"))
		}
	}
	parent, _ := router.ParentInvocation(in)
	if in.Target == wire.ServiceProfileSetAgent || in.Target == wire.ServiceProfileCheckAgent {
		agent, failure := s.opt.Router.AgentID(ctx)
		if failure != nil {
			return wire.Response{Err: failure}
		}
		if caller.PluginID != agent || in.ParentCallID == 0 || parent == nil || parent.PluginID != agent {
			return fail(denied("agent profile service requires an active agent invocation"))
		}
		if toggle, ok := request.(*wrapperspb.BoolValue); ok && !parent.AgentSwitch(toggle.Value) {
			return fail(denied("agent switch requires the matching agent command"))
		}
	}
	writeCurrent := in.Target == wire.ServiceProfileAssign || in.Target == wire.ServiceProfileSet || in.Target == wire.ServiceProfileSetAgent
	if in.Target == wire.ServiceProfileCurrent || writeCurrent {
		if in.ParentCallID == 0 || parent == nil || parent.PluginID != caller.PluginID || parent.DefaultTarget == nil {
			return fail(precondition("profile service requires an active invocation with a default target"))
		}
		if writeCurrent {
			admin, err := s.opt.Policy.IsAdmin(ctx, parent.DefaultTarget.GetAdapterId(), parent.Event.GetActor())
			if err != nil {
				return fail(err)
			}
			if !admin {
				return fail(denied("profile changes require Core Admin"))
			}
		}
	}

	// 3. 查询只读快照；写操作沿原锁顺序尝试互斥，避免在途 Handler 等待管理操作排空自身。
	if writeCurrent || in.Target == wire.ServiceProfileReplaceField {
		if !s.catalog.TryLock() {
			return fail(precondition("component management is in progress"))
		}
		defer s.catalog.Unlock()
		if !s.instances.TryLock() {
			return fail(precondition("adapter instance management is in progress"))
		}
		defer s.instances.Unlock()
	}
	lockedID := ""
	var schema *configschema.Schema
	if in.Target == wire.ServiceProfileSet || in.Target == wire.ServiceProfileSetAgent || in.Target == wire.ServiceProfileReplaceField {
		lockedID = caller.PluginID
		if in.Target != wire.ServiceProfileSetAgent && s.opt.Components.CodeConfig(lockedID) != nil {
			return fail(errCodeComponentConfig)
		}
		value, _ := s.packages.LoadOrStore(lockedID, &sync.Mutex{})
		mutex := value.(*sync.Mutex)
		if !mutex.TryLock() {
			return fail(precondition("plugin management is in progress: " + lockedID))
		}
		defer mutex.Unlock()
		var err error
		schema, err = s.profileSchema(ctx, lockedID)
		if err != nil {
			return fail(err)
		}
	}
	profiles, err := profile.NewScoped(ctx, s.opt.Store, s.opt.Settings, lockedID, schema)
	if err != nil {
		return fail(err)
	}
	var selected profile.Profile
	if parent != nil && parent.DefaultTarget != nil {
		target := parent.DefaultTarget
		selected = profiles.Resolve(target.GetAdapterInstanceId(), profile.TargetSession(target))
	}
	var response proto.Message
	var partialErr error
	switch request := request.(type) {
	case *pb.ProfileListRequest:
		all, err := profiles.List(ctx)
		if err != nil {
			return fail(err)
		}
		result := &pb.ProfileListResponse{}
		for _, p := range all {
			result.Profiles = append(result.Profiles, &pb.ProfileSummary{Id: p.ID, Name: p.Name, Sessions: uint64(p.Sessions)})
		}
		response = result
	case *pb.ProfileCurrentRequest:
		current, err := profileSummary(ctx, profiles, selected.ID)
		if err != nil {
			return fail(err)
		}
		response = &pb.ProfileCurrentResponse{Profile: current}
	case *pb.ProfileAssignRequest:
		var id *string
		if request.ProfileId != "" {
			id = &request.ProfileId
		}
		partialErr = profiles.Assign(ctx, parent.DefaultTarget.GetAdapterInstanceId(), profile.TargetSession(parent.DefaultTarget), id)
		var committed *profile.CommittedError
		if partialErr != nil && !errors.As(partialErr, &committed) {
			return fail(partialErr)
		}
		if s.opt.Router != nil {
			s.opt.Router.CommandsChanged()
		}
		response = &pb.ProfileAssignResponse{}
	case *wrapperspb.StringValue:
		instance, chatType, chat, thread, err := message.ParseSID(request.Value)
		if err != nil {
			return fail(invalid(err.Error()))
		}
		selected = profiles.Resolve(instance, message.SID(instance, chatType, chat, thread))
		response = wrapperspb.Bool(profiles.PluginEnabled(selected.ID, caller.PluginID))
	case *wrapperspb.BoolValue:
		current, err := profileSummary(ctx, profiles, selected.ID)
		if err != nil {
			return fail(err)
		}
		partialErr = s.patchProfilePlugin(ctx, profiles, selected.ID, caller.PluginID, profile.PluginPatch{Enabled: &request.Value})
		var committed *profile.CommittedError
		if partialErr != nil && !errors.As(partialErr, &committed) {
			return fail(partialErr)
		}
		response = current
	case *pb.ProfileSetRequest:
		response, partialErr, err = s.setServiceProfileField(ctx, profiles, caller.PluginID, schema, selected.ID, parent, request)
		if err != nil {
			return fail(err)
		}
	case *pb.ProfileReplaceFieldRequest:
		response, partialErr, err = s.replaceServiceProfileField(ctx, profiles, caller.PluginID, schema, request)
		if err != nil {
			return fail(err)
		}
	}

	// 4. 返回同一服务声明的响应；异步 reload 的后续结果进入原状态与日志路径。
	encoded, err := proto.Marshal(response)
	if err != nil {
		return fail(err)
	}
	result := wire.Response{Payload: wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF, SchemaID: validate.SchemaID(response), SchemaVersion: 1, Bytes: encoded}}
	if partialErr != nil {
		result.Err = fail(partialErr).Err
	}
	return result
}

// profileSummary 按 ID 查询配置文件及其当前会话数。
func profileSummary(ctx context.Context, profiles *profile.Service, selectedID string) (*pb.ProfileSummary, error) {
	all, err := profiles.List(ctx)
	if err != nil {
		return nil, err
	}
	for _, p := range all {
		if p.ID == selectedID {
			return &pb.ProfileSummary{Id: p.ID, Name: p.Name, Sessions: uint64(p.Sessions)}, nil
		}
	}
	return nil, &validate.Error{Code: pb.ErrorCode_ERROR_CODE_NOT_FOUND, Message: "profile not found: " + selectedID}
}

// setServiceProfileField 保存当前配置文件的字段。默认配置文件写入 Pending，在父调用结束后重载。
// partialErr 保留提交后的错误，err 表示无法构造成功响应。
func (s *Service) setServiceProfileField(ctx context.Context, profiles *profile.Service, pluginID string, schema *configschema.Schema, selectedID string, parent *router.Invocation, request *pb.ProfileSetRequest) (result *pb.ProfileSetResponse, partialErr, err error) {
	// 1. 验证配置文件字段和值，移除覆盖时允许 JSON null。
	if schema == nil || !slices.Contains(schema.ProfilePaths(), request.Path) {
		return nil, nil, invalid("profile validation failed at " + request.Path + ": field is not marked for profiles")
	}
	value := json.RawMessage(request.ValueJson)
	remove := bytes.Equal(bytes.TrimSpace(value), []byte("null"))
	if !remove {
		if err := schema.ValidateProfileValue(request.Path, value); err != nil {
			return nil, nil, err
		}
	}
	current, err := profileSummary(ctx, profiles, selectedID)
	if err != nil {
		return nil, nil, err
	}

	// 2. 默认配置写入 Pending，其余配置文件即时发布覆盖。
	reloading := selectedID == profile.Default
	if reloading {
		if err := s.reconcileBeforeConfigWrite(ctx, pluginID); err != nil {
			return nil, nil, err
		}
		configurations := s.configurations()
		if _, found, err := configurations.Pending(ctx, pluginID); err != nil {
			return nil, nil, err
		} else if found {
			return nil, nil, precondition("plugin already has pending config")
		}
		active, err := s.opt.Store.Component.Active(ctx, pluginID)
		if err != nil {
			return nil, nil, err
		}
		if active == "" {
			return nil, nil, precondition("plugin has no active generation")
		}
		raw, err := s.opt.Store.Component.EffectiveGenerationConfig(ctx, active)
		if err != nil {
			return nil, nil, err
		}
		var changed []byte
		if remove {
			var patch any = json.RawMessage("null")
			parts := strings.Split(request.Path, ".")
			for i := len(parts) - 1; i >= 0; i-- {
				patch = map[string]any{parts[i]: patch}
			}
			encoded, err := json.Marshal(patch)
			if err != nil {
				return nil, nil, err
			}
			changed, err = config.MergePatch([]byte(raw), encoded)
			if err != nil {
				return nil, nil, err
			}
		} else {
			changed, err = schema.ApplyProfile(json.RawMessage(raw), map[string]json.RawMessage{request.Path: value})
			if err != nil {
				return nil, nil, err
			}
		}
		if _, err := configurations.Replace(ctx, pluginID, active, changed); err != nil {
			return nil, nil, err
		}
		parent.AfterFinished(func() {
			startProfileReload(ctx, pluginID, func(ctx context.Context) error {
				return s.Reload(ctx, pluginID, false)
			})
		})
	} else {
		partialErr = s.changeProfileOverrides(ctx, profiles, pluginID, func() error {
			return profiles.PatchPlugin(ctx, selectedID, pluginID, profile.PluginPatch{Overrides: map[string]json.RawMessage{request.Path: value}})
		})
		var committed *profile.CommittedError
		if partialErr != nil && !errors.As(partialErr, &committed) {
			return nil, nil, partialErr
		}
	}
	return &pb.ProfileSetResponse{Profile: current, Reloading: reloading}, partialErr, nil
}

// replaceServiceProfileField 替换配置文件、Pending 与基础配置中的匹配值。
// 部分引用已更新时通过 partialErr 返回发布错误，err 表示无法构造成功响应。
func (s *Service) replaceServiceProfileField(ctx context.Context, profiles *profile.Service, pluginID string, schema *configschema.Schema, request *pb.ProfileReplaceFieldRequest) (result *pb.ProfileReplaceFieldResponse, partialErr, err error) {
	// 1. 校验可替换字段、secret 限制和旧值、新值。
	if schema == nil || !slices.Contains(schema.ProfilePaths(), request.Path) {
		return nil, nil, invalid("profile validation failed at " + request.Path + ": field is not marked for profiles")
	}
	for _, secretPath := range schema.SecretPaths() {
		if strings.Join(secretPath, ".") == request.Path {
			return nil, nil, invalid("profile validation failed at " + request.Path + ": secret field cannot be replaced")
		}
	}
	oldRaw := json.RawMessage(strings.TrimSpace(request.OldValueJson))
	if len(oldRaw) == 0 || !json.Valid(oldRaw) {
		return nil, nil, invalid("old_value_json must be valid JSON")
	}
	newRaw := json.RawMessage(strings.TrimSpace(request.NewValueJson))
	remove := len(newRaw) == 0 || bytes.Equal(newRaw, []byte("null"))
	if !remove {
		if err := schema.ValidateProfileValue(request.Path, newRaw); err != nil {
			return nil, nil, err
		}
	}

	if err := s.reconcileBeforeConfigWrite(ctx, pluginID); err != nil {
		return nil, nil, err
	}

	// 2. 读取同一凭证持有的发布草稿，并收集返回结果所需的配置文件摘要。
	var previous *state.RewriteFieldResult
	if value, ok := s.profileReplacements.Load(pluginID); ok {
		replacement := value.(*profileReplacement)
		if replacement.grant != request.AdminGrant {
			return nil, nil, precondition("plugin management is in progress: " + pluginID)
		}
		snapshot := replacement.rewritten
		pending, err := s.profileReplacementDraft(ctx, pluginID, replacement)
		if err != nil {
			return nil, nil, err
		}
		snapshot.Pending = pending
		previous = &snapshot
	}
	all, err := profiles.List(ctx)
	if err != nil {
		return nil, nil, err
	}
	byID := make(map[string]profile.Summary, len(all))
	for _, item := range all {
		byID[item.ID] = item
	}

	// 3. 原子改写引用，再发布已更新的覆盖和基础配置。
	rewritten, err := s.opt.Store.RewriteProfileFieldReferences(ctx, pluginID, request.Path, oldRaw, newRaw, previous, profile.OverrideValidator(pluginID, schema))
	if err != nil {
		return nil, nil, err
	}
	result = &pb.ProfileReplaceFieldResponse{
		UpdatedPending: rewritten.UpdatedPending,
	}
	for _, id := range rewritten.UpdatedProfileIDs {
		item := byID[id]
		result.UpdatedProfiles = append(result.UpdatedProfiles, &pb.ProfileSummary{Id: id, Name: item.Name, Sessions: uint64(item.Sessions)})
	}

	if len(rewritten.UpdatedProfileIDs) > 0 {
		partialErr = s.notifyProfileOverrides(ctx, pluginID)
	}
	if rewritten.UpdatedBase || previous != nil {
		applied, err := s.publishRewrittenBase(ctx, pluginID, request.AdminGrant, rewritten)
		if err != nil && len(rewritten.UpdatedProfileIDs) == 0 && !rewritten.UpdatedPending {
			return nil, nil, err
		}
		result.UpdatedBase = applied && rewritten.UpdatedBase
		partialErr = errors.Join(partialErr, err)
	}
	return result, partialErr, nil
}

// patchProfilePlugin 管理页与命令共用配置文件开关，只在提交后取消对应 Agent 任务。
func (s *Service) patchProfilePlugin(ctx context.Context, profiles *profile.Service, profileID, pluginID string, patch profile.PluginPatch) error {
	change := func() error {
		err := profiles.PatchPlugin(ctx, profileID, pluginID, patch)
		var committed *profile.CommittedError
		if err != nil && !errors.As(err, &committed) {
			return err
		}
		if patch.Enabled != nil && !*patch.Enabled && profiles.IsAgent(pluginID) && s.opt.CancelAgentProfile != nil {
			s.opt.CancelAgentProfile(pluginID, profileID)
		}
		// 单独切换开关只刷新命令，覆盖变更由 changeProfileOverrides 统一发布。
		if len(patch.Overrides) == 0 && s.opt.Router != nil {
			s.opt.Router.CommandsChanged()
		}
		return err
	}
	if len(patch.Overrides) == 0 {
		return change()
	}
	return s.changeProfileOverrides(ctx, profiles, pluginID, change)
}

// changeProfileOverrides 在写入提交后刷新命令与在线覆盖，并汇总提交后发生的错误。
func (s *Service) changeProfileOverrides(ctx context.Context, profiles *profile.Service, pluginID string, change func() error) error {
	// 1. 全局编辑需要比较各插件的有效覆盖，单插件编辑直接通知目标。
	ids := []string{pluginID}
	before := make(map[string]map[string]map[string]json.RawMessage)
	if pluginID == "" {
		plugins, err := profiles.Plugins(profile.Default)
		if err != nil {
			return err
		}
		ids = nil
		for _, plugin := range plugins {
			ids = append(ids, plugin.PluginID)
			before[plugin.PluginID] = profiles.Overrides(plugin.PluginID)
		}
	}

	// 2. 写入失败直接返回，已提交的写入继续发布在线状态。
	changeErr := change()
	var committed *profile.CommittedError
	if changeErr != nil && !errors.As(changeErr, &committed) {
		return changeErr
	}
	if s.opt.Router != nil {
		s.opt.Router.CommandsChanged()
	}

	// 3. 刷新失败时跳过旧快照比较，在线通知会重新读取已提交的覆盖。
	var failures []error
	for _, id := range ids {
		if changeErr != nil || pluginID != "" || !reflect.DeepEqual(before[id], profiles.Overrides(id)) {
			failures = append(failures, s.notifyProfileOverrides(ctx, id))
		}
	}
	if err := errors.Join(failures...); err != nil {
		return &profile.CommittedError{Err: errors.Join(changeErr, err)}
	}
	return changeErr
}

// notifyProfileOverrides 交付已提交的覆盖更新，并保留通知错误及其插件身份。
func (s *Service) notifyProfileOverrides(ctx context.Context, pluginID string) error {
	if err := s.opt.Components.NotifyProfileOverrides(ctx, pluginID); err != nil {
		return fmt.Errorf("notify profile overrides for %s: %w", pluginID, err)
	}
	return nil
}

// defaultProfileTools 将全局覆盖投影为配置文件的工具与操作身份。
func (s *Service) defaultProfileTools(ctx context.Context) (profile.ToolPolicies, error) {
	// 1. 读取全局策略及同名条目的当前目录身份。
	entries, err := s.opt.Tools.Policies(ctx)
	if err != nil {
		return profile.ToolPolicies{}, err
	}

	// 2. 同名工具与操作共用覆盖；声明缺失时按名字语法选择展示身份。
	items := []profile.ToolPolicy{}
	for _, entry := range entries {
		if entry.Override == pb.ToolPolicy_TOOL_POLICY_UNSPECIFIED {
			continue
		}

		policy := toolPolicyName(entry.Override)
		isTool := slices.Contains(entry.Identities, tool.ToolIdentity)
		operation := slices.Contains(entry.Identities, tool.OperationIdentity)
		if len(entry.Identities) == 0 {
			isTool = validate.IsServiceName(entry.Service)
			operation = !isTool
		}
		if operation {
			items = append(items, profile.ToolPolicy{Operation: &profile.Operation{PluginID: entry.PluginID, Name: entry.Service}, Policy: policy})
		}
		if isTool {
			items = append(items, profile.ToolPolicy{Tool: entry.PluginID + "/" + entry.Service, Policy: policy})
		}
	}

	return profile.ToolPolicies{Items: items}, nil
}
