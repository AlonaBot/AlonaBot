package packages

import (
	"context"
	"errors"
	"slices"
	"strings"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	reply "github.com/AlonaBot/AlonaBot/internal/api/internal/response"
	components "github.com/AlonaBot/AlonaBot/internal/core/component"
	"github.com/AlonaBot/AlonaBot/internal/core/github"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/shared/adminapi"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"google.golang.org/protobuf/proto"
)

// RegisterPackages 将管理员包查询、安装与更新服务接入固定服务分流器。
func (s *Handler) RegisterPackages(mux *router.Mux) {
	mux.Handle(wire.ServicePackageList, s.callPackage)
	mux.Handle(wire.ServicePackageInstall, s.callPackage)
	mux.Handle(wire.ServicePackageUpdate, s.callPackage)
}

// callPackage 使用父调用中可信的 Core Admin 身份执行固定程序包服务。
func (s *Handler) callPackage(ctx context.Context, _ router.Caller, in *wire.Inbound) wire.Response {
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
	var request proto.Message
	switch in.Target {
	case wire.ServicePackageList:
		request = &pb.PackageListRequest{}
	case wire.ServicePackageInstall:
		request = &pb.PackageInstallRequest{}
	case wire.ServicePackageUpdate:
		request = &pb.PackageUpdateRequest{}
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
		installs, err := s.Store.Component.Installs(ctx)
		if err != nil {
			return reply.ServiceFailure(err)
		}
		result := &pb.PackageListResponse{}
		for _, in := range installs {
			if in.Uninstalled {
				continue
			}
			unlock, acquired := s.Locks.TryLock(in.PluginID)
			if !acquired {
				return reply.ServiceFailure(problem.Precondition("component management is in progress: " + in.PluginID))
			}
			info, err := s.packageInfo(ctx, in)
			unlock()
			if err != nil {
				return reply.ServiceFailure(err)
			}
			result.Packages = append(result.Packages, info)
		}
		slices.SortFunc(result.Packages, func(a, b *pb.PackageInfo) int { return strings.Compare(a.GetId(), b.GetId()) })
		return reply.ServiceResponse(result)
	case *pb.PackageInstallRequest:
		if err := github.CheckRepository(request.GetSource()); err != nil {
			return reply.ServiceFailure(err)
		}
		installed, err := s.Installer.Install(ctx, components.Installation{InstallRequest: adminapi.InstallRequest{Source: request.GetSource(), Confirm: true, Replace: true}, FromPlugin: true})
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
func (s *Handler) updatePackage(ctx context.Context, parent *router.Invocation, id string) wire.Response {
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
	in, err := s.Catalog.Installed(ctx, id)
	if err == nil {
		result.Package, err = s.packageInfo(ctx, in)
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

// packageInfo 合并安装记录、manifest 名称与启用状态。
func (s *Handler) packageInfo(ctx context.Context, in component.Install) (*pb.PackageInfo, error) {
	m, err := s.Catalog.Manifest(ctx, in.PluginID)
	if err != nil {
		return nil, err
	}
	enabled, err := s.Store.Component.Enabled(ctx, in.PluginID)
	if err != nil {
		return nil, err
	}
	return &pb.PackageInfo{Id: in.PluginID, Name: m.Name, Version: in.Version, Role: string(in.Role), Enabled: enabled, Source: in.Source}, nil
}
