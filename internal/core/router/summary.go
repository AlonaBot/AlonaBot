package router

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/message"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/logging"
	"github.com/AlonaBot/AlonaBot/internal/core/message/summary"
	"github.com/AlonaBot/AlonaBot/internal/core/state/chat"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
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

// logEvent 结合会话目录记录入站摘要，插件与路由仅取自解析成功的点击。
func (r *Router) logEvent(ctx context.Context, event *pb.Event, pluginID, routeID string) {
	// 账号注册时已按实际连接状态记录，bot.online 也会在等待反向连接时派发。
	if event.GetEventType() == "bot.online" {
		return
	}
	chatType, title := r.summaryChat(ctx, event.GetTarget())
	switch event.GetChatType() {
	case pb.ChatType_CHAT_TYPE_PRIVATE:
		chatType = message.ChatNamePrivate
	case pb.ChatType_CHAT_TYPE_GROUP:
		chatType = message.ChatNameGroup
	case pb.ChatType_CHAT_TYPE_CHANNEL:
		chatType = message.ChatNameChannel
	}
	if event.GetChatTitle() != "" {
		title = event.GetChatTitle()
	}
	component := logging.ComponentCore
	if event.GetAdapterId() != "" {
		component = logging.ComponentAdapter
	}
	log := slog.Info
	if event.GetEventType() == "onebot11.notice" {
		log = slog.Debug
	}
	text := summary.Event(event, chatType, title, r.showMessageContent())
	attrs := []any{"component", component, "event_id", event.GetEventId(),
		"event_type", event.GetEventType(), "adapter_id", event.GetAdapterId(), "instance_id", event.GetAdapterInstanceId(), "account_id", event.GetAccountId()}
	if pluginID != "" {
		click := event.GetEventPayload().GetButtonClicked()
		text += " → " + summary.Clean(pluginID) + " / " + summary.Clean(click.GetActionId()) + " (route " + summary.Clean(routeID) + ")"
		attrs = append(attrs, "button_plugin_id", pluginID, "route_id", routeID, "action_id", click.GetActionId(), "origin_message_id", click.GetOriginPlatformMessageId())
	}
	log(text, attrs...)
}

// logHandlerFailure 已有同一平台失败摘要时只保留调试记录，独立的处理器错误仍告警。
func logHandlerFailure(ctx context.Context, pluginID, routeID string, failure *pb.ErrorInfo) {
	log := slog.Warn
	if capture := logging.CaptureFrom(ctx); capture != nil && capture.LogOutput().HasReplyFailure(wire.TraceID(ctx), pluginID, routeID, int32(failure.Code), failure.SafeMessage) {
		log = slog.Debug
	}
	reason := summary.Clean(failure.SafeMessage)
	log(fmt.Sprintf("Event handler %s of component %s failed (%s): %s", routeID, pluginID, failure.Code, reason), "plugin_id", pluginID, "route_id", routeID, "code", failure.Code, "error", reason)
}

// logReply 用实际目标、发送链和平台结果记录出站摘要。
func (r *Router) logReply(pluginID, routeID, operation string, target *pb.Target, chain *pb.MessageChain, result *pb.SendResult, safe *pb.ErrorInfo, duration time.Duration) {
	chatType, title := r.summaryChat(context.Background(), target)
	text := "[" + summary.Clean(pluginID) + "] " + summary.Target(target, chatType, title) + " ← " + summary.Chain(chain, r.showMessageContent())
	id := result.GetPrimaryPlatformMessageId()
	if id == "" && len(result.GetPlatformMessageIds()) > 0 {
		id = result.GetPlatformMessageIds()[0]
	}
	if id != "" {
		text += " (message " + summary.Clean(id) + ")"
	}
	if operation == "edit" {
		text += " (edited)"
	}
	log := slog.Info
	attrs := []any{"component", logging.ComponentAdapter, logging.KeyMessageSummary, true, "operation", operation, "caller_plugin_id", pluginID, "route_id", routeID, "platform_message_ids", result.GetPlatformMessageIds(), "adapter_id", target.GetAdapterId(), "instance_id", target.GetAdapterInstanceId(),
		"account_id", target.GetAccountId(), "status", result.GetStatus(), "duration_ms", duration.Milliseconds()}
	if safe != nil {
		log = slog.Warn
		if routeID != "" {
			text += " (route " + summary.Clean(routeID) + ")"
		}
		text += "; failed: " + summary.Clean(safe.GetSafeMessage())
		attrs = append(attrs, "code", safe.GetCode(), "error", safe.GetSafeMessage())
	} else if result.GetStatus() != pb.SendStatus_SEND_STATUS_ACCEPTED {
		log = slog.Warn
		text += "; " + result.GetStatus().String()
	}
	log(text, attrs...)
}

// showMessageContent 读取所属 Core 的摘要设置，独立 Router 缺省保留文字。
func (r *Router) showMessageContent() bool {
	return r.messageContent == nil || r.messageContent()
}
