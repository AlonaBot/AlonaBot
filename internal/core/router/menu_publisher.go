package router

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/AlonaBot/AlonaBot/contracts/command"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter"
	"github.com/AlonaBot/AlonaBot/internal/core/state/chat"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
)

// menuPublisher 使用已发布的命令和权限决定平台写入，每个实例的写入由同一工作器串行执行。
type menuPublisher struct {
	chats    *chat.Store
	commands func(context.Context, adapter.Instance, *pb.Target) ([]*pb.CommandMenuItem, error)
	allowed  func(context.Context, *commandSync, string, string) (bool, error)
	ready    func(context.Context, *commandSync) error
}

// takeChanges 交出当前批次，后续通知写入下一批。
func (worker *commandSync) takeChanges() (pending map[string]bool) {
	worker.changes.Update(func(c *menuChanges) { pending, c.pending = c.pending, make(map[string]bool) })
	return pending
}

// restoreChanges 合并失败批次，保留发布期间收到的成员变化。
func (worker *commandSync) restoreChanges(pending map[string]bool) {
	worker.changes.Update(func(c *menuChanges) {
		for id, changed := range pending {
			c.pending[id] = c.pending[id] || changed
		}
	})
}

// reconcileMenus 将模式切换、自动发布与 owner 回收放在同一个执行入口。
func (r *menuPublisher) reconcileMenus(ctx context.Context, worker *commandSync) error {
	// 1. 读取账号并认领待处理的聊天变化，写入失败时恢复整批待处理项。
	if err := ctx.Err(); err != nil {
		return err
	}
	account, err := r.chats.MenuAccount(ctx, worker.instance.AdapterID(), worker.instance.AccountID())
	if err != nil {
		return r.menuFailure(worker, err)
	}
	worker.account = account

	pending := worker.takeChanges()
	for chatID, membershipChanged := range pending {
		if membershipChanged {
			// 同一合并窗口内离群后重入，也必须重建原内容。
			worker.invalidateChatMenus(chatID)
		}
		// 首次发现路径只插入；成员关系以游标事务已提交的值为准。
		chat := chat.CommandMenuChat{AdapterID: account.AdapterID, AccountID: account.AccountID, ChatID: chatID, Active: true}
		if err := r.chats.ObserveMenuChat(ctx, chat); err != nil {
			// 保存失败保留完整待处理关系，显式 Sync 可重新处理。
			worker.restoreChanges(pending)
			return r.menuFailure(worker, err)
		}
	}

	// 2. 从已提交的成员关系刷新聊天缓存，再读取平台菜单位置。
	rows, err := r.chats.MenuChats(ctx, account.AdapterID, account.AccountID)
	if err != nil {
		return r.menuFailure(worker, err)
	}
	for _, row := range rows {
		if !row.Active || !worker.chats[row.ChatID].Active {
			worker.invalidateChatMenus(row.ChatID)
		}
		worker.chats[row.ChatID] = row
	}
	worker.changes.Update(func(c *menuChanges) {
		for id := range worker.chats {
			c.observed[id] = true
		}
	})

	positions, err := r.chats.MenuPositions(ctx, account.AdapterID, account.AccountID)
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
		if err := r.chats.SaveMenuAccount(ctx, worker.account); err != nil {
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
				allowed, err := r.allowed(ctx, worker, position.OwnerPluginID, position.ChatID)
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
	if err := r.chats.SaveMenuAccount(ctx, worker.account); err != nil {
		return r.menuFailure(worker, err)
	}

	if mode == command.ModeManual {
		return r.ready(ctx, worker)
	}
	return nil
}

// menuFailure 重置菜单就绪状态并保存最近失败原因，合并原错误与状态写入错误。
func (r *menuPublisher) menuFailure(worker *commandSync, err error) error {
	worker.account.AdapterID, worker.account.AccountID = worker.instance.AdapterID(), worker.instance.AccountID()
	worker.account.Ready, worker.account.LastError = false, err.Error()
	// 平台结果已发生时，请求取消仍需记录；数据库自身有现行 busy_timeout。
	saveErr := r.chats.SaveMenuAccount(context.WithoutCancel(worker.ctx), worker.account)
	err = errors.Join(err, saveErr)
	slog.Error(fmt.Sprintf("Failed to synchronize the command menu for instance %s: %v", worker.instance.InstanceID(), err), "adapter_instance_id", worker.instance.InstanceID(), "account_id", worker.instance.AccountID(), "error", err)
	return err
}

// deleteMenuPosition 先使已发布缓存失效，再删除平台菜单和持久化位置。
// 会话已明确失活时跳过平台删除，保留持久化位置。
func (r *menuPublisher) deleteMenuPosition(ctx context.Context, worker *commandSync, position chat.CommandMenuPosition) error {
	delete(worker.published, chat.CommandMenuKey(position.Scope, position.ChatID, position.UserID, position.LanguageCode))
	if position.ChatID != "" {
		chat, exists, err := r.chats.MenuChat(ctx, position.AdapterID, position.AccountID, position.ChatID)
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
	return r.chats.DeleteMenuPosition(context.WithoutCancel(ctx), position)
}
