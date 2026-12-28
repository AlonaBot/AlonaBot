package adapterruntime

import (
	"context"
	"errors"

	"github.com/AlonaBot/AlonaBot/contracts/adapterops"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	adapter "github.com/AlonaBot/AlonaBot/sdk/internal/adapterhost"
	"github.com/AlonaBot/AlonaBot/sdk/internal/convert"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/AlonaBot/AlonaBot/sdk/internal/session"
)

// commandMenu serializes menu operations and preserves any platform result returned with a safe error.
func (r *runtime) commandMenu(ctx context.Context, in *wire.Inbound) wire.Response {
	// 1. Select the requested instance generation and check its registered menu capability.
	request := &pb.CommandMenuRequest{}
	if err := registry.Decode(in.Payload, request); err != nil {
		return session.DispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	r.mu.Lock()
	e, safe := r.operationEntry(request.InstanceId, request.InstanceGeneration, adapterops.MenuRPC)
	if safe != nil {
		r.mu.Unlock()
		return wire.Response{Err: safe}
	}
	core := e.core
	r.mu.Unlock()

	// 2. Wait for earlier menu callbacks to return, then recheck cancellation and instance availability.
	core.commandSync.Lock()
	defer core.commandSync.Unlock()
	if err := ctx.Err(); err != nil {
		code := pb.ErrorCode_ERROR_CODE_CANCELLED
		if errors.Is(err, context.DeadlineExceeded) {
			code = pb.ErrorCode_ERROR_CODE_DEADLINE_EXCEEDED
		}
		return session.DispatchError(code, err.Error())
	}
	r.mu.Lock()
	if e.core != core || e.busy || e.instance == nil || core.stopped.Load() {
		r.mu.Unlock()
		return session.DispatchError(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "adapter instance is not running")
	}
	controller, supported := e.instance.(adapter.CommandMenuController)
	r.mu.Unlock()
	if !supported {
		return session.DispatchError(pb.ErrorCode_ERROR_CODE_UNSUPPORTED, "adapter instance does not support scoped command menus")
	}

	// 3. Execute the menu operation under the same lock used for legacy command synchronization.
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
		return session.DispatchError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "invalid adapter command menu operation")
	}
	return session.ProtoResponse(response, convert.ErrorToProto(failure))
}
