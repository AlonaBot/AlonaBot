package component

import (
	"context"
	"fmt"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/lifecycle"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/shared/concurrent"
)

// Sleep 在组件锁内核对休眠资格，激活完成后立即归还本次唤醒的租约。
type Sleep struct {
	Store        *component.Store
	Gate         *lifecycle.Gate
	Locks        *concurrent.KeyedLock[string]
	SuspendIdle  func(context.Context, string) ([]string, error)
	EnsureActive func(context.Context, string, int64) (func(), error)
}

// Suspend 让空闲的插件或 Agent 立即休眠并返回常驻路由警告，休眠策略保持不变。
func (s *Sleep) Suspend(ctx context.Context, id string) (warnings []string, err error) {
	defer problem.Finish(&err)
	doneWork, err := s.Gate.TryBeginWork()
	if err != nil {
		return nil, err
	}
	defer doneWork()

	unlock := s.Locks.Lock(id)
	defer unlock()
	if _, err := s.SleepInstall(ctx, id); err != nil {
		return nil, err
	}
	return s.SuspendIdle(ctx, id)
}

// Wake 唤醒处于休眠态的插件或 Agent；组件已在运行且激活时直接成功。
func (s *Sleep) Wake(ctx context.Context, id string) (err error) {
	defer problem.Finish(&err)
	doneWork, err := s.Gate.TryBeginWork()
	if err != nil {
		return err
	}
	defer doneWork()

	unlock := s.Locks.Lock(id)
	defer unlock()
	if _, err := s.SleepInstall(ctx, id); err != nil {
		return err
	}
	enabled, err := s.Store.Enabled(ctx, id)
	if err != nil {
		return err
	}
	if !enabled {
		return problem.Precondition("component " + id + " cannot be woken because it is not enabled")
	}
	status, err := s.Store.RuntimeStatus(ctx, id)
	if err != nil {
		return err
	}
	switch status.State {
	case component.RuntimeActive:
		return nil
	case component.RuntimeSuspended, component.RuntimeWaking:
		release, err := s.EnsureActive(ctx, id, 0)
		if err != nil {
			return err
		}
		release()
		return nil
	default:
		return problem.Precondition(fmt.Sprintf("component %s cannot be woken from state %s", id, status.State))
	}
}

// SleepInstall 查询可配置休眠的已安装插件或 Agent。
func (s *Sleep) SleepInstall(ctx context.Context, id string) (component.Install, error) {
	in, err := s.Store.GetInstall(ctx, id)
	if err != nil {
		return component.Install{}, err
	}
	if in.Uninstalled || in.Role != component.RolePlugin && in.Role != component.RoleAgent {
		return component.Install{}, &validate.Error{Code: pb.ErrorCode_ERROR_CODE_NOT_FOUND, Message: "plugin not found"}
	}
	return in, nil
}
