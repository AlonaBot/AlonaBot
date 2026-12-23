package remote

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/wire"
)

// 重试间隔从 initialRetryDelay 起逐次加倍，到 maxRetryDelay 为止。
const (
	initialRetryDelay = time.Second
	maxRetryDelay     = 30 * time.Second
)

// startRetry 控制一个实例的后台启动。
type startRetry struct {
	cancel context.CancelFunc
	done   chan struct{} // 后台启动退出后关闭
}

// unreachable 返回 err 中平台连不上或启动超时的原因。凭据、配置等重试无用的错误返回 nil。
func unreachable(err error) *pb.ErrorInfo {
	var callErr *wire.CallError
	if !errors.As(err, &callErr) {
		return nil
	}
	switch callErr.Code() {
	case pb.ErrorCode_ERROR_CODE_UNAVAILABLE, pb.ErrorCode_ERROR_CODE_DEADLINE_EXCEEDED:
		return callErr.ErrorInfo
	default:
		return nil
	}
}

// retryStart 将实例登记为正在重连，并在后台继续启动，直到成功、出现重试无用的错误或被 stopRetry 中断。
// 调用方持有 operations 锁，并已停止该实例先前的重试。
func (p *Process) retryStart(id string, config []byte, reason *pb.ErrorInfo) {
	ctx, cancel := context.WithCancel(context.Background())
	retry := &startRetry{cancel: cancel, done: make(chan struct{})}
	p.mu.Lock()
	// 超时或中断的启动仍可能在 Adapter 中完成，needsStop 使下一次启动或停用先行清理。
	entry := &instance{process: p, id: id, config: append([]byte(nil), config...), enabled: true, needsStop: true, reconnecting: reason, retry: retry, session: p.session.Session}
	p.instances[id] = entry
	delete(p.failures, id)
	p.mu.Unlock()
	slog.Warn(fmt.Sprintf("Instance %s of component %s cannot reach its platform and will keep retrying: %s", id, p.opt.PluginID, reason.GetSafeMessage()), "plugin_id", p.opt.PluginID, "instance_id", id, "error", reason.GetSafeMessage())

	go func() {
		defer close(retry.done)
		defer cancel()
		for delay := initialRetryDelay; ; delay = min(delay*2, maxRetryDelay) {
			select {
			case <-ctx.Done():
				return
			case <-time.After(delay):
			}
			err := p.attempt(ctx, id, entry.config)
			if ctx.Err() != nil {
				return
			}
			if err == nil {
				slog.Info(fmt.Sprintf("Instance %s of component %s reached its platform and started", id, p.opt.PluginID), "plugin_id", p.opt.PluginID, "instance_id", id)
				return
			}

			reason := unreachable(err)
			if reason != nil {
				p.mu.Lock()
				// attempt 清理过旧实例，本次启动又可能留下新的。
				entry.reconnecting, entry.needsStop = reason, true
				p.mu.Unlock()
				continue
			}
			p.recordStartFailure(id, err) // 先保存原因再结束重试，状态不会短暂显示为已停用。
			p.mu.Lock()
			entry.retry, entry.reconnecting = nil, nil
			p.mu.Unlock()
			slog.Error(fmt.Sprintf("Failed to start instance %s of component %s: %v", id, p.opt.PluginID, err), "plugin_id", p.opt.PluginID, "instance_id", id, "error", err)
			return
		}
	}()
}

// stopRetry 中断实例的后台启动并等待它退出，保留启用选择与配置。调用方持有 operations 锁。
func (p *Process) stopRetry(id string) {
	p.mu.Lock()
	entry := p.instances[id]
	if entry == nil || entry.retry == nil {
		p.mu.Unlock()
		return
	}
	retry := entry.retry
	p.mu.Unlock()
	retry.cancel()
	<-retry.done
	p.mu.Lock()
	defer p.mu.Unlock()
	entry.retry, entry.needsStop = nil, true
}

// stopRetries 中断全部后台启动。调用方持有 operations 锁。
func (p *Process) stopRetries() {
	p.mu.Lock()
	var ids []string
	for id, entry := range p.instances {
		if entry.retry != nil {
			entry.retry.cancel()
			ids = append(ids, id)
		}
	}
	p.mu.Unlock()
	for _, id := range ids {
		p.stopRetry(id)
	}
}
