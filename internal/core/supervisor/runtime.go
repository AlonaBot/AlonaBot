package supervisor

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
)

type runtimeKey struct {
	store *component.Store
	id    string
}

// runtimeOwners 的每个键由同一 Store 的逐插件锁保护。
var runtimeOwners sync.Map // runtimeKey → *runtimeRecord

// runtimeRecord 跟踪本次进程启动，代次相同的两次启动也有各自的记录。
type runtimeRecord struct {
	key runtimeKey
}

// write 在状态库更新运行状态及原因；已有所有者身份由调用方管理。
func (r *runtimeRecord) write(ctx context.Context, next component.RuntimeState, reason string) error {
	if r == nil {
		return nil
	}
	status, err := r.key.store.RuntimeStatus(ctx, r.key.id)
	if err != nil {
		return err
	}
	previous := status.State
	now := time.Now().UTC()
	if next == component.RuntimeActive && status.State == component.RuntimeWaking {
		status.LastWakeAt, status.LastWakeReason = now, reason
	}
	status.State, status.Reason, status.ChangedAt = next, reason, now
	if next == component.RuntimeSuspended {
		status.LastSuspendAt = status.ChangedAt
	}
	if err := r.key.store.SetRuntimeStatus(ctx, r.key.id, status); err != nil {
		return err
	}
	logRuntimeChange(r.key.id, previous, next, reason)
	return nil
}

// logRuntimeChange 在运行状态发生变化时按新状态选择日志级别和正文。
func logRuntimeChange(id string, previous, next component.RuntimeState, reason string) {
	if previous != next {
		message := fmt.Sprintf("Component %s changed from %s to %s", id, previous, next)
		level := slog.LevelDebug
		if next == component.RuntimeSuspended {
			level = slog.LevelInfo
			message = fmt.Sprintf("Component %s entered sleep", id)
		}
		if next == component.RuntimeFailed {
			level = slog.LevelError
			message = fmt.Sprintf("Component %s failed", id)
		}
		if reason != "" {
			description := reason
			if stopReason, ok := strings.CutPrefix(reason, "STOP_REASON_"); ok {
				description = strings.ToLower(strings.ReplaceAll(stopReason, "_", " "))
			}
			message += ": " + description
		}
		slog.Log(context.Background(), level, message, "plugin_id", id, "previous_state", previous, "state", next, "reason", reason)
	}
}

// writeIfCurrent 仅由当前运行状态所有者发布更新，陈旧所有者直接返回。
func (r *runtimeRecord) writeIfCurrent(ctx context.Context, next component.RuntimeState, reason string) error {
	if r == nil {
		return nil
	}
	if owner, _ := runtimeOwners.Load(r.key); owner != r {
		return nil // 状态已由另一次启动或管理操作发布。
	}
	return r.write(ctx, next, reason)
}

// release 通过原子比较删除放弃仍属于本记录的状态所有权。
func (r *runtimeRecord) release() {
	if r != nil {
		runtimeOwners.CompareAndDelete(r.key, r)
	}
}
