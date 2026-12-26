package manage

import (
	"context"
	"errors"
	"slices"
	"strings"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"google.golang.org/protobuf/proto"
)

// RegisterPackages 将管理员包查询、安装与更新服务接入固定服务分流器。
func (s *Service) RegisterPackages(mux *router.Mux) {
	mux.Handle(wire.ServicePackageList, s.callPackage)
	mux.Handle(wire.ServicePackageInstall, s.callPackage)
	mux.Handle(wire.ServicePackageUpdate, s.callPackage)
}

// callPackage 使用父调用中可信的 Core Admin 身份执行固定程序包服务。
func (s *Service) callPackage(ctx context.Context, _ router.Caller, in *wire.Inbound) wire.Response {
	// 1. Session 校验父调用仍在途，管理员身份只取自 Core 保存的父事件。
	parent, ok := router.ParentInvocation(in)
	if in.ParentCallID == 0 || !ok || parent == nil {
		return packageFailure(precondition("package service requires an active invocation"))
	}
	admin, err := s.opt.Policy.IsAdmin(ctx, parent.Event.GetAdapterId(), parent.Event.GetActor())
	if err != nil {
		return packageFailure(err)
	}
	if !admin {
		return packageFailure(denied("package service requires Core Admin"))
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
		return packageFailure(invalid("invalid package service payload metadata"))
	}
	if err := proto.Unmarshal(in.Payload.Bytes, request); err != nil {
		return packageFailure(invalid("decode package service request: " + err.Error()))
	}

	// 2. 查询保留安装记录与 manifest 原值；安装与更新复用管理流程及其完整错误。
	switch request := request.(type) {
	case *pb.PackageListRequest:
		installs, err := s.opt.Store.Component.Installs(ctx)
		if err != nil {
			return packageFailure(err)
		}
		result := &pb.PackageListResponse{}
		for _, in := range installs {
			if in.Uninstalled {
				continue
			}
			mutex := s.packageLock(in.PluginID)
			if !mutex.TryLock() {
				return packageFailure(precondition("component management is in progress: " + in.PluginID))
			}
			info, err := s.packageInfo(ctx, in)
			mutex.Unlock()
			if err != nil {
				return packageFailure(err)
			}
			result.Packages = append(result.Packages, info)
		}
		slices.SortFunc(result.Packages, func(a, b *pb.PackageInfo) int { return strings.Compare(a.GetId(), b.GetId()) })
		return packageResponse(result)
	case *pb.PackageInstallRequest:
		if err := checkRepository(request.GetSource()); err != nil {
			return packageFailure(err)
		}
		installed, err := s.Install(ctx, InstallRequest{Source: request.GetSource(), Confirm: true, Replace: true, invocation: true})
		result := &pb.PackageInstallResponse{Affected: installed.Affected}
		if installed.ID != "" {
			result.Package = &pb.PackageInfo{Id: installed.ID, Name: installed.Name, Version: installed.Version, Role: string(installed.Role), Enabled: installed.Enabled, Source: installed.Source}
		}
		var confirmation *ErrNeedsConfirm
		if errors.As(err, &confirmation) {
			result.Affected = confirmation.Affected
		}
		response := packageResponse(result)
		if err != nil && response.Err == nil {
			response.Err = packageFailure(err).Err
		}
		return response
	case *pb.PackageUpdateRequest:
		return s.updatePackage(ctx, parent, request.GetId())
	}
	panic("unregistered package service")
}

// updatePackage 将 id 更新到来源的最新发布，并返回更新后的安装记录；已是最新版本时不重启组件。
// 更新须先等目标处理完已接纳的事件，因此拒绝更新当前调用链中的组件，否则两边会互相等待。
func (s *Service) updatePackage(ctx context.Context, parent *router.Invocation, id string) wire.Response {
	if id == parent.PluginID || slices.Contains(parent.Chain, id) {
		return packageFailure(precondition("component is handling this call and cannot be updated from it: " + id))
	}
	_, updateErr := s.Update(ctx, id, InstallRequest{invocation: true}, false)
	if errors.Is(updateErr, errUpToDate) {
		updateErr = nil
	}

	// 更新提交后仍可能启动失败，此时安装记录与错误一并返回。
	result := &pb.PackageUpdateResponse{}
	var confirmation *ErrNeedsConfirm
	if errors.As(updateErr, &confirmation) {
		result.Affected = confirmation.Affected
	}
	in, err := s.installed(ctx, id)
	if err == nil {
		result.Package, err = s.packageInfo(ctx, in)
	}
	response := packageResponse(result)
	if updateErr != nil {
		err = updateErr
	}
	if err != nil {
		response.Err = packageFailure(failure(err)).Err
	}
	return response
}

// packageInfo 合并安装记录、manifest 名称与启用状态。
func (s *Service) packageInfo(ctx context.Context, in component.Install) (*pb.PackageInfo, error) {
	m, err := s.manifest(ctx, in.PluginID)
	if err != nil {
		return nil, err
	}
	enabled, err := s.opt.Store.Component.Enabled(ctx, in.PluginID)
	if err != nil {
		return nil, err
	}
	return &pb.PackageInfo{Id: in.PluginID, Name: m.Name, Version: in.Version, Role: string(in.Role), Enabled: enabled, Source: in.Source}, nil
}

// packageFailure 将确认要求和类型化管理错误转换为程序包服务的安全错误。
func packageFailure(err error) wire.Response {
	code := pb.ErrorCode_ERROR_CODE_INTERNAL
	var confirmation *ErrNeedsConfirm
	var detail *validate.Error
	if errors.As(err, &confirmation) {
		code = pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION
	} else if errors.As(err, &detail) {
		code = detail.Code
	}
	return wire.Response{Err: &pb.ErrorInfo{Code: code, SafeMessage: err.Error()}}
}

// packageResponse 编码程序包服务的 Protobuf 响应，编码失败时返回错误响应。
func packageResponse(message proto.Message) wire.Response {
	encoded, err := proto.Marshal(message)
	if err != nil {
		return packageFailure(err)
	}
	return wire.Response{Payload: wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF, SchemaID: validate.SchemaID(message), SchemaVersion: 1, Bytes: encoded}}
}
