// Package profiles 提供配置文件的管理入口。
package profiles

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	"github.com/AlonaBot/AlonaBot/contracts/message"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	reply "github.com/AlonaBot/AlonaBot/internal/api/internal/response"
	"github.com/AlonaBot/AlonaBot/internal/core/config/apply"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/profile"
	"github.com/AlonaBot/AlonaBot/internal/core/profile/edit"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/tool/policies"
	"github.com/AlonaBot/AlonaBot/internal/shared/adminapi"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

// Register 注册配置文件管理入口，并与安装和实例管理共用锁顺序。
func (s *Handler) Register(mux *http.ServeMux) {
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
			if r.Method != http.MethodGet && s.Router != nil {
				s.Router.CommandsChanged()
			}
		})
	}

	register("GET "+adminapi.Prefix+"/profiles", func(p *profile.Service, w http.ResponseWriter, r *http.Request) {
		result, err := p.List(r.Context())
		reply.Respond(w, result, err)
	})

	register("POST "+adminapi.Prefix+"/profiles", func(p *profile.Service, w http.ResponseWriter, r *http.Request) {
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

	register("PATCH "+adminapi.Prefix+"/profiles/{id}", func(p *profile.Service, w http.ResponseWriter, r *http.Request) {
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

	register("DELETE "+adminapi.Prefix+"/profiles/{id}", func(p *profile.Service, w http.ResponseWriter, r *http.Request) {
		reply.Respond(w, struct{}{}, s.ProfilesEditor.ChangeProfileOverrides(r.Context(), p, "", func() error { return p.Delete(r.Context(), r.PathValue("id")) }))
	})

	register("GET "+adminapi.Prefix+"/profiles/{id}/session-access", func(p *profile.Service, w http.ResponseWriter, r *http.Request) {
		result, err := p.SessionAccess(r.Context(), r.PathValue("id"))
		reply.Respond(w, result, err)
	})

	register("PUT "+adminapi.Prefix+"/profiles/{id}/session-access", func(p *profile.Service, w http.ResponseWriter, r *http.Request) {
		var request profile.SessionAccess
		if err := reply.Decode(r, &request); err != nil {
			reply.Respond(w, nil, err)
			return
		}
		reply.Respond(w, struct{}{}, p.PutSessionAccess(r.Context(), r.PathValue("id"), request))
	})

	profileAssignmentRoutes(register)
	s.profileOverrideRoutes(register)
	mux.HandleFunc("PUT "+adminapi.Prefix+"/profiles/"+profile.Default+"/tools", s.putDefaultProfileTools)
}

// profileAssignmentRoutes 注册实例和会话的配置文件分配，沿用配置文件管理的请求锁。
func profileAssignmentRoutes(register func(string, func(*profile.Service, http.ResponseWriter, *http.Request))) {
	register("GET "+adminapi.Prefix+"/profiles/assignments", func(p *profile.Service, w http.ResponseWriter, r *http.Request) {
		reply.Respond(w, p.Assignments(), nil)
	})

	register("PUT "+adminapi.Prefix+"/profiles/assignments/instances/{instance}", func(p *profile.Service, w http.ResponseWriter, r *http.Request) {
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

	register("PUT "+adminapi.Prefix+"/profiles/assignments/sessions", func(p *profile.Service, w http.ResponseWriter, r *http.Request) {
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
func (s *Handler) profileOverrideRoutes(register func(string, func(*profile.Service, http.ResponseWriter, *http.Request))) {
	register("GET "+adminapi.Prefix+"/profiles/{id}/plugins", func(p *profile.Service, w http.ResponseWriter, r *http.Request) {
		result, err := p.Plugins(r.PathValue("id"))
		reply.Respond(w, result, err)
	})

	register("PATCH "+adminapi.Prefix+"/profiles/{id}/plugins/{plugin_id}", func(p *profile.Service, w http.ResponseWriter, r *http.Request) {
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

	register("POST "+adminapi.Prefix+"/profiles/{id}/plugins/{plugin_id}/prune", func(p *profile.Service, w http.ResponseWriter, r *http.Request) {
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

	register("GET "+adminapi.Prefix+"/profiles/{id}/platform", func(p *profile.Service, w http.ResponseWriter, r *http.Request) {
		result, err := p.Platform(r.PathValue("id"))
		reply.Respond(w, result, err)
	})

	register("PUT "+adminapi.Prefix+"/profiles/{id}/platform", func(p *profile.Service, w http.ResponseWriter, r *http.Request) {
		var request profile.Platform
		if err := reply.Decode(r, &request); err != nil {
			reply.Respond(w, nil, err)
			return
		}
		reply.Respond(w, struct{}{}, p.PutPlatform(r.Context(), r.PathValue("id"), request))
	})

	register("GET "+adminapi.Prefix+"/profiles/{id}/tools", func(p *profile.Service, w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if id == profile.Default {
			result, err := s.ProfilesEditor.DefaultProfileTools(r.Context())
			reply.Respond(w, result, err)
			return
		}

		result, err := p.Tools(id)
		reply.Respond(w, result, err)
	})

	register("PUT "+adminapi.Prefix+"/profiles/{id}/tools", func(p *profile.Service, w http.ResponseWriter, r *http.Request) {
		var request profile.ToolPolicies
		if err := reply.Decode(r, &request); err != nil {
			reply.Respond(w, nil, err)
			return
		}
		reply.Respond(w, struct{}{}, p.PutTools(r.Context(), r.PathValue("id"), request))
	})
}

// putDefaultProfileTools 转换默认配置文件的条目身份，再沿用全局批量写入。
func (s *Handler) putDefaultProfileTools(w http.ResponseWriter, r *http.Request) {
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

// RegisterProfiles 将可信调用的配置文件服务接入固定服务分流器，写入复用管理互斥。
func (s *Handler) RegisterProfiles(mux *router.Mux) {
	for _, name := range []string{wire.ServiceProfileList, wire.ServiceProfileCurrent, wire.ServiceProfileAssign, wire.ServiceProfileSet, wire.ServiceProfileSetAgent, wire.ServiceProfileCheckAgent, wire.ServiceProfileReplaceField} {
		mux.Handle(name, s.callProfile)
	}
}

// callProfile 执行固定配置文件服务；提交后失败时在同一响应中返回结果载荷和错误。
func (s *Handler) callProfile(ctx context.Context, caller router.Caller, in *wire.Inbound) wire.Response {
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
			return wire.Response{Err: &pb.ErrorInfo{Code: detail.Code, SafeMessage: problem.ManagementSafeMessage(err, detail)}}
		}
		return wire.Response{Err: &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INTERNAL, SafeMessage: err.Error()}}
	}
	if in.Payload.Encoding != pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF || in.Payload.SchemaID != validate.SchemaID(request) || in.Payload.SchemaVersion != 1 {
		return fail(problem.Invalid("invalid profile service payload metadata"))
	}
	if err := proto.Unmarshal(in.Payload.Bytes, request); err != nil {
		return fail(problem.Invalid("decode profile service request: " + err.Error()))
	}

	// 2. 会话和管理员身份来自 Core 保留的父附件，不接受插件自报的 Target 或 Actor。
	// replace_field 使用代理签发的请求期凭证；list 保持免 invocation 查询。
	if request, ok := request.(*pb.ProfileReplaceFieldRequest); ok {
		if !s.AdminGrants.Check(request.AdminGrant, caller.PluginID, caller.GenerationID) {
			return fail(problem.Denied("profile field replacement requires an active admin page request"))
		}
	}
	parent, _ := router.ParentInvocation(in)
	if in.Target == wire.ServiceProfileSetAgent || in.Target == wire.ServiceProfileCheckAgent {
		agent, failure := s.Router.AgentID(ctx)
		if failure != nil {
			return wire.Response{Err: failure}
		}
		if caller.PluginID != agent || in.ParentCallID == 0 || parent == nil || parent.PluginID != agent {
			return fail(problem.Denied("agent profile service requires an active agent invocation"))
		}
		if toggle, ok := request.(*wrapperspb.BoolValue); ok && !parent.AgentSwitch(toggle.Value) {
			return fail(problem.Denied("agent switch requires the matching agent command"))
		}
	}
	writeCurrent := in.Target == wire.ServiceProfileAssign || in.Target == wire.ServiceProfileSet || in.Target == wire.ServiceProfileSetAgent
	if in.Target == wire.ServiceProfileCurrent || writeCurrent {
		if in.ParentCallID == 0 || parent == nil || parent.PluginID != caller.PluginID || parent.DefaultTarget == nil {
			return fail(problem.Precondition("profile service requires an active invocation with a default target"))
		}
		if writeCurrent {
			admin, err := s.Policy.IsAdmin(ctx, parent.DefaultTarget.GetAdapterId(), parent.Event.GetActor())
			if err != nil {
				return fail(err)
			}
			if !admin {
				return fail(problem.Denied("profile changes require Core Admin"))
			}
		}
	}

	// 3. 查询只读快照；写操作沿原锁顺序尝试互斥，避免在途 Handler 等待管理操作排空自身。
	if writeCurrent || in.Target == wire.ServiceProfileReplaceField {
		if !s.CatalogLock.TryLock() {
			return fail(problem.Precondition("component management is in progress"))
		}
		defer s.CatalogLock.Unlock()
		if !s.InstanceLock.TryLock() {
			return fail(problem.Precondition("adapter instance management is in progress"))
		}
		defer s.InstanceLock.Unlock()
	}
	lockedID := ""
	var schema *configschema.Schema
	if in.Target == wire.ServiceProfileSet || in.Target == wire.ServiceProfileSetAgent || in.Target == wire.ServiceProfileReplaceField {
		lockedID = caller.PluginID
		if in.Target != wire.ServiceProfileSetAgent && s.Projection.CodeConfig(lockedID) != nil {
			return fail(apply.ErrCodeComponentConfig)
		}
		unlock, acquired := s.Locks.TryLock(lockedID)
		if !acquired {
			return fail(problem.Precondition("plugin management is in progress: " + lockedID))
		}
		defer unlock()
		var err error
		schema, err = s.ProfilesEditor.ProfileSchema(ctx, lockedID)
		if err != nil {
			return fail(err)
		}
	}
	profiles, err := profile.NewScoped(ctx, s.Store, s.Settings, lockedID, schema)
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
		current, err := edit.ProfileSummary(ctx, profiles, selected.ID)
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
		if s.Router != nil {
			s.Router.CommandsChanged()
		}
		response = &pb.ProfileAssignResponse{}
	case *wrapperspb.StringValue:
		instance, chatType, chat, thread, err := message.ParseSID(request.Value)
		if err != nil {
			return fail(problem.Invalid(err.Error()))
		}
		selected = profiles.Resolve(instance, message.SID(instance, chatType, chat, thread))
		response = wrapperspb.Bool(profiles.PluginEnabled(selected.ID, caller.PluginID))
	case *wrapperspb.BoolValue:
		current, err := edit.ProfileSummary(ctx, profiles, selected.ID)
		if err != nil {
			return fail(err)
		}
		partialErr = s.ProfilesEditor.PatchProfilePlugin(ctx, profiles, selected.ID, caller.PluginID, profile.PluginPatch{Enabled: &request.Value})
		var committed *profile.CommittedError
		if partialErr != nil && !errors.As(partialErr, &committed) {
			return fail(partialErr)
		}
		response = current
	case *pb.ProfileSetRequest:
		response, partialErr, err = s.ProfilesEditor.SetServiceProfileField(ctx, profiles, caller.PluginID, schema, selected.ID, parent, request)
		if err != nil {
			return fail(err)
		}
	case *pb.ProfileReplaceFieldRequest:
		response, partialErr, err = s.ProfilesEditor.ReplaceServiceProfileField(ctx, profiles, caller.PluginID, schema, request)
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
