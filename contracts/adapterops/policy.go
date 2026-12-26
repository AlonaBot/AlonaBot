package adapterops

import (
	"slices"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/message"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
)

// actionOperationPrefix 给平台动作加上前缀，避免和普通插件操作使用同一个策略键。
const actionOperationPrefix = "adapter.action/"

// ActionOperation 为已校验的限定动作名生成策略键，同名动作的所有版本共用该键。
func ActionOperation(name string) string {
	return actionOperationPrefix + name
}

// ActionOperationName 去掉策略键前缀，缺少前缀时返回空字符串。调用方负责校验限定动作名。
func ActionOperationName(operation string) string {
	name, ok := strings.CutPrefix(operation, actionOperationPrefix)
	if !ok {
		return ""
	}
	return name
}

// AllowsChatType 报告 target 的会话类型是否满足动作声明。
// 非会话动作或未声明允许类型时返回 true，以兼容旧适配器。
func AllowsChatType(action *pb.ActionDeclaration, target *pb.Target) bool {
	allowed := action.GetAllowedChatTypes()
	if action.GetScope() != pb.ActionScope_ACTION_SCOPE_CHAT || len(allowed) == 0 {
		return true
	}
	chatType, ok := TargetChatType(target)
	if !ok {
		return false
	}
	return slices.Contains(allowed, chatType)
}

// TargetChatType 从 target.chat_id 的场景前缀解析聊天类型；缺少会话或为 other/未知前缀时返回 false。
func TargetChatType(target *pb.Target) (pb.ChatType, bool) {
	prefix, _, found := strings.Cut(target.GetChatId(), ":")
	if !found {
		return pb.ChatType_CHAT_TYPE_UNSPECIFIED, false
	}
	switch prefix {
	case message.ChatNamePrivate:
		return pb.ChatType_CHAT_TYPE_PRIVATE, true
	case message.ChatNameGroup:
		return pb.ChatType_CHAT_TYPE_GROUP, true
	case message.ChatNameChannel:
		return pb.ChatType_CHAT_TYPE_CHANNEL, true
	default:
		return pb.ChatType_CHAT_TYPE_UNSPECIFIED, false
	}
}
