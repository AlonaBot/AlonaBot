package sdk

import (
	"context"
	"errors"

	"github.com/AlonaBot/AlonaBot/contracts/adapterops"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk/adapter"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/convert"
)

// commandMenu 在冻结能力和实例代次准入后串行执行菜单操作，保留平台结果与安全错误。
func (r *adapterRuntime) commandMenu(ctx context.Context, in *wire.Inbound) wire.Response {
	// 1. 按冻结能力与实例代次取得菜单执行对象。
	request := &pb.CommandMenuRequest{}
	if err := decodeInvocation(in.Payload, request); err != nil {
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	r.mu.Lock()
	entry, safe := r.operationEntry(request.InstanceId, request.InstanceGeneration, adapterops.CommandsCapability)
	if safe != nil {
		r.mu.Unlock()
		return wire.Response{Err: safe}
	}
	core := entry.core
	r.mu.Unlock()

	// 2. 与传统同步共用实际执行锁，RPC 到期后仍等待平台回调结束。
	core.commandSync.Lock()
	defer core.commandSync.Unlock()
	if err := ctx.Err(); err != nil {
		code := pb.ErrorCode_ERROR_CODE_CANCELLED
		if errors.Is(err, context.DeadlineExceeded) {
			code = pb.ErrorCode_ERROR_CODE_DEADLINE_EXCEEDED
		}
		return dispatchError(code, err.Error())
	}
	r.mu.Lock()
	if entry.core != core || entry.busy || entry.instance == nil || core.stopped.Load() {
		r.mu.Unlock()
		return dispatchError(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "adapter instance is not running")
	}
	controller, supported := entry.instance.(adapter.CommandMenuController)
	r.mu.Unlock()
	if !supported {
		return dispatchError(pb.ErrorCode_ERROR_CODE_UNSUPPORTED, "adapter instance does not support scoped command menus")
	}

	// 3. 调用对应菜单方法，平台结果和安全错误同时返回。
	menu := convert.MenuFromProto(request.Menu)
	response := &pb.CommandMenuResponse{}
	var failure *errcode.Error
	switch request.Operation {
	case "set":
		failure = controller.SetCommandMenu(ctx, menu)
	case "get":
		var commands []adapter.CommandMenuEntry
		commands, failure = controller.GetCommandMenu(ctx, menu.Scope, menu.LanguageCode)
		response.Commands = convert.MenuToProto(adapter.CommandMenu{Commands: commands}).Commands
	case "delete":
		failure = controller.DeleteCommandMenu(ctx, menu.Scope, menu.LanguageCode)
	default:
		return dispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "invalid adapter command menu operation")
	}
	return adapterResponse(response, convert.ErrorToProto(failure))
}
