package profiles

import (
	"context"
	"errors"
	"sync"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	"github.com/AlonaBot/AlonaBot/contracts/message"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/api/internal/request"
	reply "github.com/AlonaBot/AlonaBot/internal/api/internal/response"
	"github.com/AlonaBot/AlonaBot/internal/core/config/apply"
	"github.com/AlonaBot/AlonaBot/internal/core/policy"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/profile"
	"github.com/AlonaBot/AlonaBot/internal/core/profile/edit"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

// RPCHandler 用可信父调用或页面授权限定插件可读写的 Profile 范围。
// 写入与 HTTP 共用锁，插件路径只尝试获取，避免与组件排空互相等待。
type RPCHandler struct {
	Editor                    *edit.Editor
	CatalogLock, InstanceLock *sync.Mutex
	Policy                    *policy.Policy
	AgentID                   func(context.Context) (string, *pb.ErrorInfo)
	CommandsChanged           func()
}

// Register 登记配置文件查询、会话绑定、Agent 开关和字段替换服务。
func (s *RPCHandler) Register(mux *router.Mux) {
	mux.Handle(wire.ServiceProfileList, request.Protobuf(&pb.ProfileListRequest{}, s.callProfile))
	mux.Handle(wire.ServiceProfileCurrent, request.Protobuf(&pb.ProfileCurrentRequest{}, s.callProfile))
	mux.Handle(wire.ServiceProfileAssign, request.Protobuf(&pb.ProfileAssignRequest{}, s.callProfile))
	mux.Handle(wire.ServiceProfileSetAgent, request.Protobuf(&wrapperspb.BoolValue{}, s.callProfile))
	mux.Handle(wire.ServiceProfileCheckAgent, request.Protobuf(&wrapperspb.StringValue{}, s.callProfile))
	mux.Handle(wire.ServiceProfileSet, request.Protobuf(&pb.ProfileSetRequest{}, s.callProfile))
	mux.Handle(wire.ServiceProfileReplaceField, request.Protobuf(&pb.ProfileReplaceFieldRequest{}, s.callProfile))
}

// callProfile 执行固定配置文件服务；提交后失败时在同一响应中返回结果载荷和错误。
func (s *RPCHandler) callProfile(ctx context.Context, caller router.Caller, in *wire.Inbound, request proto.Message) wire.Response {
	// 1. 固定服务使用各自的 Protobuf 载荷，先校验元数据再解码。
	if in.Payload.Encoding != pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF || in.Payload.SchemaID != validate.SchemaID(request) || in.Payload.SchemaVersion != 1 {
		return profileFailure(problem.Invalid("invalid profile service payload metadata"))
	}
	if err := proto.Unmarshal(in.Payload.Bytes, request); err != nil {
		return profileFailure(problem.Invalid("decode profile service request: " + err.Error()))
	}

	// 2. 会话和管理员身份来自 Core 保留的父附件，不接受插件自报的 Target 或 Actor。
	parent, _ := router.ParentInvocation(in)
	writeCurrent := in.Target == wire.ServiceProfileAssign || in.Target == wire.ServiceProfileSet || in.Target == wire.ServiceProfileSetAgent
	requireAdmin := in.Target == wire.ServiceProfileAssign || in.Target == wire.ServiceProfileSetAgent
	if failure := s.authorize(ctx, caller, in, parent, request, writeCurrent, requireAdmin); failure != nil {
		return wire.Response{Err: failure}
	}

	// 3. 只读查询按调用范围读取配置；写操作沿原锁顺序尝试互斥，避免在途插件调用与等待它排空的组件操作相互阻塞。
	if writeCurrent || in.Target == wire.ServiceProfileReplaceField {
		if !s.CatalogLock.TryLock() {
			return profileFailure(problem.Precondition("component management is in progress"))
		}
		defer s.CatalogLock.Unlock()
		if !s.InstanceLock.TryLock() {
			return profileFailure(problem.Precondition("adapter instance management is in progress"))
		}
		defer s.InstanceLock.Unlock()
	}
	lockedID := ""
	var schema *configschema.Schema
	if in.Target == wire.ServiceProfileSet || in.Target == wire.ServiceProfileSetAgent || in.Target == wire.ServiceProfileReplaceField {
		lockedID = caller.PluginID
		if in.Target != wire.ServiceProfileSetAgent && s.Editor.Projection.CodeConfig(lockedID) != nil {
			return profileFailure(apply.ErrCodeComponentConfig)
		}
		unlock, acquired := s.Editor.Locks.TryLock(lockedID)
		if !acquired {
			return profileFailure(problem.Precondition("plugin management is in progress: " + lockedID))
		}
		defer unlock()
		var err error
		schema, err = s.Editor.ProfileSchema(ctx, lockedID)
		if err != nil {
			return profileFailure(err)
		}
	}
	profiles, err := s.Editor.ScopedProfiles(ctx, lockedID, schema)
	if err != nil {
		return profileFailure(err)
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
			return profileFailure(err)
		}
		result := &pb.ProfileListResponse{}
		for _, p := range all {
			summary := &pb.ProfileSummary{Id: p.ID, Name: p.Name, Sessions: uint64(p.Sessions)}
			if caller.PluginID != "" {
				summary.PresetId = profiles.PluginPresetID(p.ID, caller.PluginID)
				if summary.PresetId != "" {
					if preset, err := profiles.PresetByID(caller.PluginID, summary.PresetId); err == nil {
						summary.PresetName = preset.Name
					}
				}
			}
			result.Profiles = append(result.Profiles, summary)
		}
		response = result
	case *pb.ProfileCurrentRequest:
		current, err := edit.ProfileSummary(ctx, profiles, selected.ID, caller.PluginID)
		if err != nil {
			return profileFailure(err)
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
			return profileFailure(partialErr)
		}
		s.CommandsChanged()
		response = &pb.ProfileAssignResponse{}
	case *wrapperspb.StringValue:
		instance, chatType, chat, thread, err := message.ParseSID(request.Value)
		if err != nil {
			return profileFailure(problem.Invalid(err.Error()))
		}
		selected = profiles.Resolve(instance, message.SID(instance, chatType, chat, thread))
		response = wrapperspb.Bool(profiles.PluginEnabled(selected.ID, caller.PluginID))
	case *wrapperspb.BoolValue:
		current, err := edit.ProfileSummary(ctx, profiles, selected.ID, caller.PluginID)
		if err != nil {
			return profileFailure(err)
		}
		partialErr = s.Editor.PatchProfilePlugin(ctx, profiles, selected.ID, caller.PluginID, profile.PluginPatch{Enabled: &request.Value})
		var committed *profile.CommittedError
		if partialErr != nil && !errors.As(partialErr, &committed) {
			return profileFailure(partialErr)
		}
		response = current
	case *pb.ProfileSetRequest:
		response, partialErr, err = s.Editor.SetServiceProfileField(ctx, profiles, caller.PluginID, schema, selected.ID, parent, request)
		if err != nil {
			return profileFailure(err)
		}
	case *pb.ProfileReplaceFieldRequest:
		response, partialErr, err = s.Editor.ReplaceServiceProfileField(ctx, profiles, caller.PluginID, schema, request)
		if err != nil {
			return profileFailure(err)
		}
	}

	// 4. 返回同一服务声明的响应；异步 reload 的后续结果进入原状态与日志路径。
	result := reply.ServiceResponse(response)
	if result.Err == nil && partialErr != nil {
		result.Err = profileFailure(partialErr).Err
	}
	return result
}

// profileFailure 对外只返回配置操作可公开的错误，保留原始协议错误码。
func profileFailure(err error) wire.Response {
	var detail *validate.Error
	if errors.As(err, &detail) {
		return wire.Response{Err: &pb.ErrorInfo{Code: detail.Code, SafeMessage: problem.SafeMessage(err, detail)}}
	}
	return wire.Response{Err: &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INTERNAL, SafeMessage: err.Error()}}
}

// authorize 核对当前操作所需的页面凭证、Agent 调用或管理员权限，读列表无需父调用。
func (s *RPCHandler) authorize(ctx context.Context, caller router.Caller, in *wire.Inbound, parent *router.Invocation, request proto.Message, writeCurrent, requireAdmin bool) *pb.ErrorInfo {
	if request, ok := request.(*pb.ProfileReplaceFieldRequest); ok {
		if !s.Editor.AdminGrants.Check(request.AdminGrant, caller.PluginID, caller.GenerationID) {
			return profileFailure(problem.Denied("profile field replacement requires an active admin page request")).Err
		}
	}
	if in.Target == wire.ServiceProfileSetAgent || in.Target == wire.ServiceProfileCheckAgent {
		agent, failure := s.AgentID(ctx)
		if failure != nil {
			return failure
		}
		if caller.PluginID != agent || in.ParentCallID == 0 || parent == nil || parent.PluginID != agent {
			return profileFailure(problem.Denied("agent profile service requires an active agent invocation")).Err
		}
		if toggle, ok := request.(*wrapperspb.BoolValue); ok && !parent.AgentSwitch(toggle.Value) {
			return profileFailure(problem.Denied("agent switch requires the matching agent command")).Err
		}
	}
	if in.Target == wire.ServiceProfileCurrent || writeCurrent {
		if in.ParentCallID == 0 || parent == nil || parent.PluginID != caller.PluginID || parent.DefaultTarget == nil {
			return profileFailure(problem.Precondition("profile service requires an active invocation with a default target")).Err
		}
		if requireAdmin {
			admin, err := s.Policy.IsAdmin(ctx, parent.DefaultTarget.GetAdapterId(), parent.Event.GetActor())
			if err != nil {
				return profileFailure(err).Err
			}
			if !admin {
				return profileFailure(problem.Denied("profile changes require Core Admin")).Err
			}
		}
	}
	return nil
}
