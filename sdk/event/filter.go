package event

import "github.com/AlonaBot/AlonaBot/sdk/message"

// MessageFilter 声明 Core 在交付消息事件前按 OR 匹配的条件。
type MessageFilter struct {
	ToMe            bool               // 匹配发给本机器人的消息。
	ChatTypes       []message.ChatType // 匹配任一列出的会话类型。
	WakeWordsConfig string             // 字符串列表字段的点分路径。
	TriggersConfig  string             // 触发方式多选字段的点分路径；替代 ToMe 和 ChatTypes，并要求 WakeWordsConfig。
}
