package component

import (
	"context"
	"fmt"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/idle"
	"github.com/AlonaBot/AlonaBot/internal/core/lifecycle"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/shared/concurrent"
)

// SleepEvent 描述最近一次唤醒或休眠的原因及时间。
type SleepEvent struct {
	Reason string `json:"reason"`
	At     string `json:"at"`
}

// SleepRuntime 描述组件的启用状态、Active 代次和最近唤醒与休眠记录。
type SleepRuntime struct {
	Enabled      bool                   `json:"enabled"`
	GenerationID string                 `json:"generation_id"`
	State        component.RuntimeState `json:"state"`
	Reason       string                 `json:"reason"`
	ChangedAt    string                 `json:"changed_at"`
	LastWake     *SleepEvent            `json:"last_wake,omitempty"`
	LastSuspend  *SleepEvent            `json:"last_suspend,omitempty"`
}

// Sleep 在组件锁内核对休眠资格，激活完成后立即归还本次唤醒的租约。
type Sleep struct {
	Store        *component.Store
	Gate         *lifecycle.Gate
	Locks        *concurrent.KeyedLock[string]
	Inspect      func(ctx context.Context, in component.Install) (idle.Policy, error)
	SuspendIdle  func(context.Context, string) ([]string, error)
	EnsureActive func(context.Context, string, int64) (func(), error)
}

// Policy 读取可配置休眠组件的生效策略与准入原因。
func (s *Sleep) Policy(ctx context.Context, id string) (policy idle.Policy, err error) {
	defer problem.Finish(&err)
	in, err := s.SleepInstall(ctx, id)
	if err != nil {
		return idle.Policy{}, err
	}
	if s.Inspect == nil {
		return idle.Policy{}, problem.Precondition("sleep policy is unavailable")
	}
	return s.Inspect(ctx, in)
}

// Target 核对目标属于可配置休眠的已安装插件或 Agent，并返回其组件标识。
func (s *Sleep) Target(ctx context.Context, id string) (pluginID string, err error) {
	defer problem.Finish(&err)
	in, err := s.SleepInstall(ctx, id)
	if err != nil {
		return "", err
	}
	return in.PluginID, nil
}

// Runtime 返回组件的启用状态、Active 代次和最近唤醒与休眠记录。
func (s *Sleep) Runtime(ctx context.Context, id string) (result SleepRuntime, err error) {
	defer problem.Finish(&err)
	in, err := s.SleepInstall(ctx, id)
	if err != nil {
		return SleepRuntime{}, err
	}
	enabled, err := s.Store.Enabled(ctx, in.PluginID)
	if err != nil {
		return SleepRuntime{}, err
	}
	generation, err := s.Store.Active(ctx, in.PluginID)
	if err != nil {
		return SleepRuntime{}, err
	}
	status, err := s.Store.RuntimeStatus(ctx, in.PluginID)
	if err != nil {
		return SleepRuntime{}, err
	}

	result = SleepRuntime{
		Enabled:      enabled,
		GenerationID: generation,
		State:        status.State,
		Reason:       status.Reason,
		ChangedAt:    status.ChangedAt.UTC().Format(time.RFC3339),
	}
	if !status.LastWakeAt.IsZero() {
		result.LastWake = &SleepEvent{Reason: status.LastWakeReason, At: status.LastWakeAt.UTC().Format(time.RFC3339)}
	}
	if !status.LastSuspendAt.IsZero() {
		result.LastSuspend = &SleepEvent{Reason: "idle", At: status.LastSuspendAt.UTC().Format(time.RFC3339)}
	}
	return result, nil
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
