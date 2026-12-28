package remote

import (
	"log/slog"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/logging"
	"github.com/AlonaBot/AlonaBot/internal/core/message/summary"
)

// logAccount 在实例注册或连接状态变化时记录账号，等待反向连接的实例也已注册。
func (entry *instance) logAccount(state string, event *pb.Event) {
	adapterID := entry.process.opt.AdapterID
	text := summary.Clean(adapterID + "/" + entry.id + " account " + entry.account)
	if entry.displayName != nil {
		text += " (" + summary.Clean(*entry.displayName) + ")"
	}
	if entry.username != "" {
		text += " @" + summary.Clean(entry.username)
	}
	attrs := []any{logging.KeyComponent, logging.ComponentAdapter, logging.KeyAdapterID, adapterID, logging.KeyInstanceID, entry.id, "account_id", entry.account}
	if event != nil {
		attrs = append(attrs, "event_id", event.EventId, "event_type", event.EventType)
	}
	if entry.reconnecting != nil {
		state += ": " + summary.Clean(entry.reconnecting.SafeMessage)
	}
	slog.Info(text+" "+state, attrs...)
}

// InstanceStatus 返回实例的当前运行状态，以及最近失败或正在重连的原因，配置由装配处提供。
func (p *Process) InstanceStatus(instanceID string) (state, safeError string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if entry := p.instances[instanceID]; entry != nil && entry.running {
		if entry.reconnecting != nil {
			return "reconnecting", entry.reconnecting.SafeMessage
		}
		return "running", ""
	}
	if entry := p.instances[instanceID]; entry != nil && entry.retry != nil {
		return "reconnecting", entry.reconnecting.SafeMessage
	}
	if message, failed := p.failures[instanceID]; failed {
		return "failed", message
	}
	return "stopped", ""
}

// RecordFailure 保存装配阶段发现的实例配置失败，原配置与启用选择保持不变。
func (p *Process) RecordFailure(instanceID, safeError string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.failures[instanceID] = safeError
}

// ForgetFailure 在配置创建、保存或删除后清除旧失败说明，避免实例名复用携带旧诊断。
func (p *Process) ForgetFailure(instanceID string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.failures, instanceID)
}
