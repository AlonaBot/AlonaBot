package router

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/logging"
	"github.com/AlonaBot/AlonaBot/internal/core/message/summary"
	"github.com/AlonaBot/AlonaBot/internal/core/state/chat"
	"github.com/AlonaBot/AlonaBot/internal/wire"
)

// summaryChat 从会话目录读取展示类型和名称，缺少目录或目标时使用空值。
func (r *Router) summaryChat(ctx context.Context, target *pb.Target) (string, string) {
	// MenuStore 在仅派发的独立 Router 中可省略；Core 装配始终绑定同一会话目录。
	if r.menuStore == nil || target == nil {
		return "", ""
	}
	chat, _, err := r.menuStore.Chat.Get(ctx, chat.Key{InstanceID: target.GetAdapterInstanceId(), ChatID: target.GetChatId()})
	if err != nil {
		slog.Warn(fmt.Sprintf("Failed to read the conversation name for %s/%s: %v", target.GetAdapterId(), target.GetChatId(), err), "error", err)
	}
	return chat.ChatType, chat.Title
}

// logEvent 结合事件类型与会话目录记录入站消息摘要。
func (r *Router) logEvent(ctx context.Context, event *pb.Event) {
	chatType, title := r.summaryChat(ctx, event.GetTarget())
	switch event.GetChatType() {
	case pb.ChatType_CHAT_TYPE_PRIVATE:
		chatType = "private"
	case pb.ChatType_CHAT_TYPE_GROUP:
		chatType = "group"
	case pb.ChatType_CHAT_TYPE_CHANNEL:
		chatType = "channel"
	}
	if event.GetChatTitle() != "" {
		title = event.GetChatTitle()
	}
	component := logging.ComponentCore
	if event.GetAdapterId() != "" {
		component = logging.ComponentAdapter
	}
	slog.InfoContext(ctx, summary.Event(event, chatType, title, r.showMessageContent()), "component", component, "event_id", event.GetEventId(),
		"event_type", event.GetEventType(), "adapter_id", event.GetAdapterId(), "instance_id", event.GetAdapterInstanceId(), "account_id", event.GetAccountId())
}

// logReply 用实际目标、发送链和平台结果记录出站摘要。
func (r *Router) logReply(ctx context.Context, operation string, target *pb.Target, chain *pb.MessageChain, result *pb.SendResult, safe *pb.ErrorInfo, duration time.Duration) {
	chatType, title := r.summaryChat(context.Background(), target)
	text := summary.Target(target, chatType, title) + " ← " + summary.Chain(chain, r.showMessageContent())
	if operation == "edit" {
		text += " (edited)"
	}
	level := slog.LevelInfo
	attrs := []any{"component", logging.ComponentAdapter, logging.KeyMessageSummary, true, "operation", operation, "adapter_id", target.GetAdapterId(), "instance_id", target.GetAdapterInstanceId(),
		"account_id", target.GetAccountId(), "status", result.GetStatus(), "duration_ms", duration.Milliseconds(), "trace_id", wire.TraceID(ctx)}
	if safe != nil {
		level = slog.LevelWarn
		text += "; failed: " + summary.Clean(safe.GetSafeMessage())
		attrs = append(attrs, "code", safe.GetCode(), "error", safe.GetSafeMessage())
	} else if result.GetStatus() != pb.SendStatus_SEND_STATUS_ACCEPTED {
		level = slog.LevelWarn
		text += "; " + result.GetStatus().String()
	}
	slog.Log(ctx, level, text, attrs...)
}

// showMessageContent 读取所属 Core 的摘要设置，独立 Router 缺省保留文字。
func (r *Router) showMessageContent() bool {
	return r.messageContent == nil || r.messageContent()
}
