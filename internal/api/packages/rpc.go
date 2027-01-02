package packages

import (
	"context"
	"errors"
	"slices"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/release"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/api/internal/request"
	reply "github.com/AlonaBot/AlonaBot/internal/api/internal/response"
	components "github.com/AlonaBot/AlonaBot/internal/core/component"
	"github.com/AlonaBot/AlonaBot/internal/core/packages"
	"github.com/AlonaBot/AlonaBot/internal/core/policy"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/profile/edit"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"google.golang.org/protobuf/proto"
)

// RPCHandler 使用父事件的管理员身份查询、安装或更新组件。
type RPCHandler struct {
	Profiles  *edit.Editor
	Installer *components.Installer
	Inventory *components.Inventory
	Policy    *policy.Policy
}

// Register 将管理员包查询、安装与更新服务接入固定服务分流器。
func (s *RPCHandler) Register(mux *router.Mux) {
	mux.Handle(wire.ServiceComponentSkills, request.Protobuf(&pb.ComponentSkillsRequest{}, s.componentSkills))
	mux.Handle(wire.ServicePackageList, request.Protobuf(&pb.PackageListRequest{}, s.callPackage))
	mux.Handle(wire.ServicePackageInstall, request.Protobuf(&pb.PackageInstallRequest{}, s.callPackage))
	mux.Handle(wire.ServicePackageUpdate, request.Protobuf(&pb.PackageUpdateRequest{}, s.callPackage))
}

// callPackage 使用父调用中可信的 Core Admin 身份执行固定程序包服务。
func (s *RPCHandler) callPackage(ctx context.Context, _ router.Caller, in *wire.Inbound, request proto.Message) wire.Response {
	// 1. Session 校验父调用仍在途，管理员身份只取自 Core 保存的父事件。
	parent, ok := router.ParentInvocation(in)
	if in.ParentCallID == 0 || !ok || parent == nil {
		return reply.ServiceFailure(problem.Precondition("package service requires an active invocation"))
	}
	admin, err := s.Policy.IsAdmin(ctx, parent.Event.GetAdapterId(), parent.Event.GetActor())
	if err != nil {
		return reply.ServiceFailure(err)
	}
	if !admin {
		return reply.ServiceFailure(problem.Denied("package service requires Core Admin"))
	}
	if in.Payload.Encoding != pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF || in.Payload.SchemaID != validate.SchemaID(request) || in.Payload.SchemaVersion != 1 {
		return reply.ServiceFailure(problem.Invalid("invalid package service payload metadata"))
	}
	if err := proto.Unmarshal(in.Payload.Bytes, request); err != nil {
		return reply.ServiceFailure(problem.Invalid("decode package service request: " + err.Error()))
	}

	// 2. 查询保留安装记录与 manifest 原值；安装与更新复用管理流程及其完整错误。
	switch request := request.(type) {
	case *pb.PackageListRequest:
		items, err := s.Inventory.ListInstalled(ctx)
		if err != nil {
			return reply.ServiceFailure(err)
		}
		result := &pb.PackageListResponse{Packages: make([]*pb.PackageInfo, 0, len(items))}
		for _, item := range items {
			result.Packages = append(result.Packages, packageSummaryProto(item))
		}
		return reply.ServiceResponse(result)
	case *pb.PackageInstallRequest:
		source, ok := release.ParseRepository(request.GetSource())
		if !ok {
			return reply.ServiceFailure(problem.Invalid("source must be owner/repo or a GitHub repository URL"))
		}
		installed, err := s.Installer.Install(ctx, components.Installation{InstallRequest: packages.InstallRequest{Source: source, Confirm: true, Replace: true}, FromPlugin: true})
		result := &pb.PackageInstallResponse{Affected: installed.Affected}
		if installed.ID != "" {
			result.Package = &pb.PackageInfo{Id: installed.ID, Name: installed.Name, Version: installed.Version, Role: string(installed.Role), Enabled: installed.Enabled, Source: installed.Source}
		}
		var confirmation *problem.ErrNeedsConfirm
		if errors.As(err, &confirmation) {
			result.Affected = confirmation.Affected
		}
		response := reply.ServiceResponse(result)
		if err != nil && response.Err == nil {
			response.Err = reply.ServiceFailure(err).Err
		}
		return response
	case *pb.PackageUpdateRequest:
		return s.updatePackage(ctx, parent, request.GetId())
	}
	panic("unregistered package service")
}

// updatePackage 将 id 更新到来源的最新发布，并返回更新后的安装记录；已是最新版本时不重启组件。
// 更新须先等目标处理完已接纳的事件，因此拒绝更新当前调用链中的组件，否则两边会互相等待。
func (s *RPCHandler) updatePackage(ctx context.Context, parent *router.Invocation, id string) wire.Response {
	if id == parent.PluginID || slices.Contains(parent.Chain, id) {
		return reply.ServiceFailure(problem.Precondition("component is handling this call and cannot be updated from it: " + id))
	}
	_, updateErr := s.Installer.Update(ctx, id, components.Installation{FromPlugin: true}, false)
	if errors.Is(updateErr, components.ErrUpToDate) {
		updateErr = nil
	}

	// 更新提交后仍可能启动失败，此时安装记录与错误一并返回。
	result := &pb.PackageUpdateResponse{}
	var confirmation *problem.ErrNeedsConfirm
	if errors.As(updateErr, &confirmation) {
		result.Affected = confirmation.Affected
	}
	item, err := s.Inventory.InstalledSummary(ctx, id)
	if err == nil {
		result.Package = packageSummaryProto(item)
	}
	response := reply.ServiceResponse(result)
	if updateErr != nil {
		err = updateErr
	}
	if err != nil {
		response.Err = reply.ServiceFailure(problem.Failure(err)).Err
	}
	return response
}

// packageSummaryProto 将已安装组件基础信息转换为协议响应结构。
func packageSummaryProto(item components.InstalledSummary) *pb.PackageInfo {
	return &pb.PackageInfo{
		Id:      item.ID,
		Name:    item.Name,
		Version: item.Version,
		Role:    string(item.Role),
		Enabled: item.Enabled,
		Source:  item.Source,
	}
}

// componentSkills 只接受当前 Agent 的 Session，保留管理页和定时任务的无父事件调用。
func (s *RPCHandler) componentSkills(ctx context.Context, caller router.Caller, in *wire.Inbound, msg proto.Message) wire.Response {
	agent, err := s.Profiles.Store.Component.AgentID(ctx)
	if err != nil {
		return reply.ServiceFailure(err)
	}
	if agent == "" || caller.PluginID != agent {
		return reply.ServiceFailure(problem.Denied("component skills require the active agent"))
	}
	if in.Payload.Encoding != pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF || in.Payload.SchemaID != validate.SchemaID(msg) || in.Payload.SchemaVersion != 1 {
		return reply.ServiceFailure(problem.Invalid("invalid component skills payload metadata"))
	}
	if err := proto.Unmarshal(in.Payload.Bytes, msg); err != nil {
		return reply.ServiceFailure(problem.Invalid("decode component skills request: " + err.Error()))
	}
	profiles, err := s.Profiles.ScopedProfiles(ctx, agent, nil)
	if err != nil {
		return reply.ServiceFailure(err)
	}
	result, err := s.Inventory.Skills(ctx, msg.(*pb.ComponentSkillsRequest), profiles.PluginEnabled)
	if err != nil {
		return reply.ServiceFailure(err)
	}
	return reply.ServiceResponse(result)
}
