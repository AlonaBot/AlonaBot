package sdk

import (
	"github.com/AlonaBot/AlonaBot/sdk/event"
	"github.com/AlonaBot/AlonaBot/sdk/internal/rules"
)

// Rule 在本次调用中判断是否执行 Handler，错误交由调用边界处理。
type Rule func(*RuleContext) (bool, error)

// Any 按顺序返回首个匹配或错误。
//
// Deprecated: 使用 rule.Any。
func Any(values ...Rule) Rule { return rules.Any(values...) }

// ToMe 匹配指向本机器人的标准消息。
//
// Deprecated: 使用 rule.ToMe。
func ToMe() Rule {
	return rules.ToMe[*RuleContext](func() event.Type { return MessageCreated })
}

// NotCommand 匹配尚未被命令层消费的消息。
//
// Deprecated: 使用 rule.NotCommand。
func NotCommand() Rule { return rules.NotCommand[*RuleContext]() }

// checkRules 拒绝 nil Rule，并报告首个无效条件在注册链中的位置。
func checkRules(values []Rule) error { return rules.Check(values) }
