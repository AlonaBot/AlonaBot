package router

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/command"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/state/chat"
	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"github.com/AlonaBot/AlonaBot/internal/logscope"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"google.golang.org/protobuf/proto"
)

const (
	menuScopeDefault = string(command.MenuDefault)
	menuScopeChat    = string(command.MenuChat)
	menuReadyEvent   = "bot.command_menu_ready"
)

type menuOperation struct {
	admin   bool // 仅管理认证后的调试入口设置。
	ctx     context.Context
	caller  Caller
	request *pb.CommandMenuRequest
	result  chan wire.Response
}

// run 在菜单 worker 执行一条请求，继承归属并随 worker 停止而取消。
func (operation *menuOperation) run(r *Router, worker *commandSync) wire.Response {
	ctx, cancel := context.WithCancel(operation.ctx)
	defer context.AfterFunc(worker.ctx, cancel)()
	defer cancel()
	ctx, leave := logscope.Enter(ctx)
	defer leave()
	return r.executeMenuOperation(ctx, worker, operation)
}

// observeMenuChatLocked 只登记处理提示，由 worker 异步登记首次聊天并按已提交关系发布。
func (r *Router) observeMenuChatLocked(ev *pb.Event) {
	worker := r.commandSyncs[ev.GetAdapterInstanceId()]
	chatID := ev.GetTarget().GetChatId()
	if worker == nil || worker.controller == nil || chatID == "" || ev.GetAccountId() != worker.instance.AccountID() || ev.GetEventType() == menuReadyEvent {
		return
	}
	membershipChanged := ev.GetEventType() == "member.joined" && ev.GetEventPayload().GetMemberJoined().GetMemberExternalUserId() == ev.GetAccountId() ||
		ev.GetEventType() == "member.left" && ev.GetEventPayload().GetMemberLeft().GetMemberExternalUserId() == ev.GetAccountId()
	if worker.observed[chatID] && !membershipChanged {
		return
	}
	worker.observed[chatID] = true
	worker.pending[chatID] = worker.pending[chatID] || membershipChanged
	if worker.due.IsZero() {
		worker.due = time.Now().Add(commandSyncWindow)
	}
	select {
	case worker.wake <- struct{}{}:
	default:
	} // 合并提示，普通消息立即继续派发。
}

// runManagedMenus 按调度时间对账受管菜单，并串行执行该实例的显式菜单操作。
func (r *Router) runManagedMenus(worker *commandSync) {
	if r.menuStore == nil {
		slog.Error(fmt.Sprintf("Command menu synchronization for instance %s requires a configured store", worker.instance.InstanceID()), "adapter_instance_id", worker.instance.InstanceID())
		return
	}

	// 1. 工作器启动时尝试一次菜单对账。失败后仍进入循环。
	r.reconcileMenus(worker.ctx, worker)

	// 2. 串行等待操作、唤醒和对账期限；唤醒后重新读取调度时间。
	for {
		r.mu.Lock()
		due := worker.due
		r.mu.Unlock()

		var timer *time.Timer
		var deadline <-chan time.Time
		if !due.IsZero() {
			timer = time.NewTimer(time.Until(due))
			deadline = timer.C
		}

		select {
		case <-worker.ctx.Done():
			if timer != nil {
				timer.Stop()
			}
			return
		case operation := <-worker.operations:
			if timer != nil {
				timer.Stop()
			}
			operation.result <- operation.run(r, worker)
		case <-worker.wake:
			if timer != nil {
				timer.Stop()
			}
		case <-deadline:
			r.mu.Lock()
			worker.due = time.Time{}
			r.mu.Unlock()
			r.reconcileMenus(worker.ctx, worker)
		}
	}
}

// reconcileMenus 将模式切换、自动发布与 owner 回收放在同一个执行入口。
func (r *Router) reconcileMenus(ctx context.Context, worker *commandSync) error {
	// 1. 读取账号并认领待处理的聊天变化，写入失败时恢复整批待处理项。
	if err := ctx.Err(); err != nil {
		return err
	}
	account, err := r.menuStore.Chat.MenuAccount(ctx, worker.instance.AdapterID(), worker.instance.AccountID())
	if err != nil {
		return r.menuFailure(worker, err)
	}
	worker.account = account

	r.mu.Lock()
	pending := worker.pending
	worker.pending = make(map[string]bool)
	r.mu.Unlock()
	for chatID, membershipChanged := range pending {
		if membershipChanged {
			// 同一合并窗口内离群后重入，也必须重建原内容。
			worker.invalidateChatMenus(chatID)
		}
		// 首次发现路径只插入；成员关系以游标事务已提交的值为准。
		chat := chat.CommandMenuChat{AdapterID: account.AdapterID, AccountID: account.AccountID, ChatID: chatID, Active: true}
		if err := r.menuStore.Chat.ObserveMenuChat(ctx, chat); err != nil {
			// 保存失败保留完整待处理关系，显式 Sync 可重新处理。
			r.mu.Lock()
			for id, changed := range pending {
				worker.pending[id] = worker.pending[id] || changed
			}
			r.mu.Unlock()
			return r.menuFailure(worker, err)
		}
	}

	// 2. 从已提交的成员关系刷新聊天缓存，再读取平台菜单位置。
	rows, err := r.menuStore.Chat.MenuChats(ctx, account.AdapterID, account.AccountID)
	if err != nil {
		return r.menuFailure(worker, err)
	}
	for _, row := range rows {
		if !row.Active || !worker.chats[row.ChatID].Active {
			worker.invalidateChatMenus(row.ChatID)
		}
		worker.chats[row.ChatID] = row
	}
	r.mu.Lock()
	for id := range worker.chats {
		worker.observed[id] = true
	}
	r.mu.Unlock()

	positions, err := r.menuStore.Chat.MenuPositions(ctx, account.AdapterID, account.AccountID)
	if err != nil {
		return r.menuFailure(worker, err)
	}

	// 3. 模式变化先落盘，再按当前模式发布自动菜单或回收失效位置。
	config := worker.controller.CommandMenuConfig()
	mode := command.ModeManual
	if config.GetAutoSyncCommands() {
		mode = command.ModeAuto
	}
	if worker.account.Mode != mode {
		clear(worker.published)
		worker.account.ClearAutomatic = account.Mode == command.ModeAuto && config.GetClearCommandsOnDisable()
		worker.account.Mode, worker.account.Ready = mode, false
		// 先保存切换意图，部分自动发布后再转手动也能识别并清理已写入的位置。
		if err := r.menuStore.Chat.SaveMenuAccount(ctx, worker.account); err != nil {
			return r.menuFailure(worker, err)
		}
	}

	if mode == command.ModeManual {
		for _, position := range positions {
			chat := worker.chats[position.ChatID]
			if position.ChatID != "" && !chat.Active {
				continue
			}
			remove := worker.account.ClearAutomatic && position.Mode == command.ModeAuto
			if !remove && position.Mode == command.ModeManual {
				allowed, err := r.menuOwnerAllowed(ctx, worker, position.OwnerPluginID, position.ChatID)
				if err != nil {
					return r.menuFailure(worker, err)
				}
				remove = !allowed
			}
			if remove {
				if err := r.deleteMenuPosition(ctx, worker, position); err != nil {
					return r.menuFailure(worker, err)
				}
			}
		}
	} else if err := r.publishAutomaticMenus(ctx, worker, positions); err != nil {
		return r.menuFailure(worker, err)
	}

	// 4. 完成本轮对账后记录就绪，手动模式再通知符合条件的组件。
	worker.account.Mode, worker.account.Ready, worker.account.LastError = mode, true, ""
	if err := r.menuStore.Chat.SaveMenuAccount(ctx, worker.account); err != nil {
		return r.menuFailure(worker, err)
	}

	if mode == command.ModeManual {
		return r.notifyMenuReady(ctx, worker)
	}
	return nil
}

// menuFailure 重置菜单就绪状态并保存最近失败原因，合并原错误与状态写入错误。
func (r *Router) menuFailure(worker *commandSync, err error) error {
	worker.account.AdapterID, worker.account.AccountID = worker.instance.AdapterID(), worker.instance.AccountID()
	worker.account.Ready, worker.account.LastError = false, err.Error()
	// 平台结果已发生时，请求取消仍需记录；数据库自身有现行 busy_timeout。
	saveErr := r.menuStore.Chat.SaveMenuAccount(context.WithoutCancel(worker.ctx), worker.account)
	err = errors.Join(err, saveErr)
	slog.Error(fmt.Sprintf("Failed to synchronize the command menu for instance %s: %v", worker.instance.InstanceID(), err), "adapter_instance_id", worker.instance.InstanceID(), "account_id", worker.instance.AccountID(), "error", err)
	return err
}

// menuOwnerAllowed 检查组件及其配置文件是否允许持有指定会话的菜单。
func (r *Router) menuOwnerAllowed(ctx context.Context, worker *commandSync, pluginID, chatID string) (bool, error) {
	// 1. 确认组件有可用路由，或仍处于已安装和启用状态。
	r.mu.Lock()
	_, available := r.routeSourcesLocked()[pluginID]
	r.mu.Unlock()
	if !available {
		installed, err := r.menuStore.Component.GetInstall(ctx, pluginID)
		if errors.Is(err, database.ErrNotFound) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if installed.Uninstalled {
			return false, nil
		}
		enabled, err := r.menuStore.Component.Enabled(ctx, pluginID)
		if err != nil || !enabled {
			return false, err
		}
	}

	// 2. 先检查实例访问权；账号级菜单通过后可直接返回。
	allowed, err := r.menuStore.Component.AdapterInstanceAllowed(ctx, pluginID, worker.instance.InstanceID())
	if err != nil || !allowed || chatID == "" {
		return allowed, err
	}

	// 3. 会话级菜单还须通过 Profile 开关、全局拒绝列表与会话准入。
	target := menuTarget(worker, chatID)
	_, enabled, err := r.Profile(ctx, pluginID, target)
	if err != nil || !enabled {
		return false, err
	}

	if r.policy != nil {
		if failure := r.policy.CheckSessionAccess(ctx, target); failure != nil {
			if failure.GetCode() == pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED {
				return false, nil
			}
			return false, &wire.CallError{ErrorInfo: failure}
		}
	}
	return true, nil
}

// menuTarget 以当前菜单工作器的实例和账号创建会话目标。
func menuTarget(worker *commandSync, chatID string) *pb.Target {
	return &pb.Target{AdapterId: worker.instance.AdapterID(), AdapterInstanceId: worker.instance.InstanceID(), AccountId: worker.instance.AccountID(), ChatId: chatID}
}

// menuPosition 从协议作用域和语言生成带模式及所有者的持久化位置。
func menuPosition(worker *commandSync, menu *pb.CommandMenu, mode command.Mode, owner string) chat.CommandMenuPosition {
	return chat.CommandMenuPosition{AdapterID: worker.instance.AdapterID(), AccountID: worker.instance.AccountID(), Scope: menu.GetScope().GetType(), ChatID: menu.GetScope().GetChatId(), UserID: menu.GetScope().GetUserId(), LanguageCode: menu.GetLanguageCode(), Mode: mode, OwnerPluginID: owner}
}

// positionMenu 将持久化位置投影为平台操作所需的作用域和语言。
func positionMenu(position chat.CommandMenuPosition) *pb.CommandMenu {
	return &pb.CommandMenu{Scope: &pb.CommandMenuScope{Type: position.Scope, ChatId: position.ChatID, UserId: position.UserID}, LanguageCode: position.LanguageCode}
}

// invalidateChatMenus 移除会话在当前工作器中的菜单缓存与通知记录。
func (worker *commandSync) invalidateChatMenus(chatID string) {
	for key, menu := range worker.published {
		if menu.GetScope().GetChatId() == chatID {
			delete(worker.published, key)
		}
	}
	for key := range worker.notified {
		if key.chatID == chatID {
			delete(worker.notified, key)
		}
	}
}

// deleteMenuPosition 先使已发布缓存失效，再删除平台菜单和持久化位置。
// 会话已明确失活时跳过平台删除，保留持久化位置。
func (r *Router) deleteMenuPosition(ctx context.Context, worker *commandSync, position chat.CommandMenuPosition) error {
	delete(worker.published, chat.CommandMenuKey(position.Scope, position.ChatID, position.UserID, position.LanguageCode))
	if position.ChatID != "" {
		chat, exists, err := r.menuStore.Chat.MenuChat(ctx, position.AdapterID, position.AccountID, position.ChatID)
		if err != nil {
			return err
		}
		if exists && !chat.Active {
			return nil
		}
	}
	if _, failure := worker.controller.CommandMenu(ctx, "delete", positionMenu(position)); failure != nil {
		return &wire.CallError{ErrorInfo: failure}
	}
	return r.menuStore.Chat.DeleteMenuPosition(context.WithoutCancel(ctx), position)
}

// menuResponse 编码菜单结果，并将原调用错误转换为协议错误。
func menuResponse(message *pb.CommandMenuResponse, err error) wire.Response {
	out := wire.Response{}
	if message != nil {
		encoded, encodeErr := proto.Marshal(message)
		if encodeErr != nil {
			return menuResponse(nil, encodeErr)
		}
		out.Payload = wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF, SchemaID: validate.SchemaID(message), SchemaVersion: handlerSchemaVersion, Bytes: encoded}
	}

	if err == nil {
		return out
	}
	var call *wire.CallError
	if errors.As(err, &call) {
		out.Err = proto.CloneOf(call.ErrorInfo)
		if err.Error() != call.Error() {
			out.Err.SafeMessage = err.Error()
		}
		return out
	}

	code := pb.ErrorCode_ERROR_CODE_INTERNAL
	if errors.Is(err, context.Canceled) {
		code = pb.ErrorCode_ERROR_CODE_CANCELLED
	}
	if errors.Is(err, context.DeadlineExceeded) {
		code = pb.ErrorCode_ERROR_CODE_DEADLINE_EXCEEDED
	}
	out.Err = &pb.ErrorInfo{Code: code, SafeMessage: err.Error()}
	return out
}

// menuError 构造带指定错误码的菜单调用错误。
func menuError(code pb.ErrorCode, message string) error {
	return &wire.CallError{ErrorInfo: &pb.ErrorInfo{Code: code, SafeMessage: message}}
}

// commandMenuService 解码菜单操作，核对调用上下文并提交给目标实例的菜单工作器。
func (r *Router) commandMenuService(ctx context.Context, caller Caller, in *wire.Inbound) wire.Response {
	// 1. 解码协议载荷，缺省实例只能取自有效的可信父调用。
	request := &pb.CommandMenuRequest{}
	if in.Payload.Encoding != pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF || in.Payload.SchemaID != validate.SchemaID(request) || in.Payload.SchemaVersion != handlerSchemaVersion {
		return menuResponse(nil, menuError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "expected CommandMenuRequest protobuf schema version 1"))
	}
	if err := proto.Unmarshal(in.Payload.Bytes, request); err != nil {
		return menuResponse(nil, menuError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "decode command menu request: "+err.Error()))
	}

	parent, _ := ParentInvocation(in)
	if request.InstanceId == "" && parent != nil && in.ParentCallID != 0 {
		request.InstanceId = parent.Event.GetAdapterInstanceId()
	}

	// 2. 找到目标实例的菜单工作器，确认它支持作用域菜单。
	r.mu.Lock()
	worker := r.commandSyncs[request.InstanceId]
	r.mu.Unlock()
	if worker == nil || worker.controller == nil {
		return menuResponse(nil, menuError(pb.ErrorCode_ERROR_CODE_UNSUPPORTED, "adapter instance does not support scoped command menus"))
	}

	// 3. 向工作器提交操作并等待结果，请求或工作器结束时停止等待。
	operation := &menuOperation{ctx: ctx, caller: caller, request: request, result: make(chan wire.Response, 1)}
	select {
	case worker.operations <- operation:
	case <-ctx.Done():
		return menuResponse(nil, ctx.Err())
	case <-worker.ctx.Done():
		return menuResponse(nil, menuError(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "adapter instance is unavailable"))
	}

	select {
	case response := <-operation.result:
		return response
	case <-ctx.Done():
		return menuResponse(nil, ctx.Err())
	case <-worker.ctx.Done():
		return menuResponse(nil, menuError(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "adapter instance is unavailable"))
	}
}

// executeMenuOperation 在菜单工作器上复核权限并执行平台操作，操作或工作器取消时终止等待。
func (r *Router) executeMenuOperation(ctx context.Context, worker *commandSync, operation *menuOperation) wire.Response {
	// 1. 排除已取消的操作。仅插件调用复核当前 Session 和菜单权限。
	if err := ctx.Err(); err != nil {
		return menuResponse(nil, err)
	}
	if worker.ctx.Err() != nil {
		return menuResponse(nil, menuError(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "adapter instance is unavailable"))
	}
	if _, active := r.PluginFor(operation.caller); !operation.admin && !active {
		return menuResponse(nil, menuError(pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, "plugin session is no longer active"))
	}

	request := operation.request
	chatID := request.GetMenu().GetScope().GetChatId()
	allowed, err := true, error(nil)
	if !operation.admin {
		allowed, err = r.menuOwnerAllowed(ctx, worker, operation.caller.PluginID, chatID)
	}
	if err != nil {
		return menuResponse(nil, err)
	}
	if !allowed {
		return menuResponse(nil, menuError(pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED, "plugin is not allowed to manage this command menu"))
	}

	// 2. 直接执行状态查询和对账；单位置操作先校验请求的菜单。
	switch request.Operation {
	case "status":
		positions, err := r.menuStore.Chat.MenuPositions(ctx, worker.instance.AdapterID(), worker.instance.AccountID())
		if err != nil {
			return menuResponse(nil, err)
		}
		response := &pb.CommandMenuResponse{Config: proto.CloneOf(worker.controller.CommandMenuConfig()), Ready: worker.account.Ready, LastError: worker.account.LastError}
		for _, position := range positions {
			response.Positions = append(response.Positions, &pb.CommandMenuPosition{Scope: positionMenu(position).Scope, LanguageCode: position.LanguageCode, Mode: string(position.Mode), OwnerPluginId: position.OwnerPluginID})
		}
		return menuResponse(response, nil)
	case "sync":
		clear(worker.published)
		return menuResponse(&pb.CommandMenuResponse{}, r.reconcileMenus(ctx, worker))
	case "set", "get", "delete":
		if err := checkMenu(request.Menu, request.Operation == "set", operation.admin); err != nil {
			return menuResponse(nil, err)
		}
	default:
		return menuResponse(nil, menuError(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "invalid command menu operation"))
	}

	// 3. 读取当前聊天与菜单模式，只有符合准入条件时才调用平台。
	membership, exists, err := r.menuStore.Chat.MenuChat(ctx, worker.instance.AdapterID(), worker.instance.AccountID(), chatID)
	if err != nil {
		return menuResponse(nil, err)
	}
	if exists && !membership.Active {
		return menuResponse(nil, menuError(pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, "bot has left this chat"))
	}
	if request.Operation != "get" && (worker.controller.CommandMenuConfig().GetAutoSyncCommands() || !worker.account.Ready) {
		return menuResponse(nil, menuError(pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, "manual command menus are not ready"))
	}

	// 准入在实际执行前重读；成功回执后才转移 owner，失败保留上次所有权。
	response, failure := worker.controller.CommandMenu(ctx, request.Operation, request.Menu)
	if failure != nil {
		return menuResponse(response, &wire.CallError{ErrorInfo: failure})
	}

	// 4. 平台 set 或 delete 成功后更新所有权记录。写入不受请求取消影响。
	position := menuPosition(worker, request.Menu, command.ModeManual, operation.caller.PluginID)
	if request.Operation == "set" {
		err = r.menuStore.Chat.SaveMenuPosition(context.WithoutCancel(ctx), position)
	}
	if request.Operation == "delete" {
		err = r.menuStore.Chat.DeleteMenuPosition(context.WithoutCancel(ctx), position)
	}
	if err != nil {
		return menuResponse(nil, r.menuFailure(worker, err))
	}

	if !exists && request.Operation == "set" {
		membership = chat.CommandMenuChat{AdapterID: worker.instance.AdapterID(), AccountID: worker.instance.AccountID(), ChatID: chatID, Active: true}
		worker.chats[chatID] = membership
	}
	return menuResponse(response, nil)
}
