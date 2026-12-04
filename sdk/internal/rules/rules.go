// Package rules 共享根 SDK 与 rule 分类包的条件组合实现。
package rules

import (
	"fmt"
	"slices"

	"github.com/AlonaBot/AlonaBot/sdk/event"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// Any 按顺序返回首个匹配或错误；空列表不匹配，含 nil 的组合在 Run 收集注册时报错。
func Any[R ~func(C) (bool, error), C any](rules ...R) R {
	if Check(rules) != nil {
		return nil
	}
	rules = slices.Clone(rules)
	return func(c C) (bool, error) {
		for _, rule := range rules {
			matched, err := rule(c)
			if err != nil || matched {
				return matched, err
			}
		}
		return false, nil
	}
}

// ToMe 匹配标准 message.created 中指向本机器人的消息。
func ToMe[C interface{ Event() *message.Event }]() func(C) (bool, error) {
	return func(c C) (bool, error) {
		incoming := c.Event()
		if incoming == nil || incoming.Type != event.MessageCreated.Name() {
			return false, nil
		}
		payload, ok := incoming.Payload.(*message.CreatedPayload)
		return ok && payload != nil && payload.ToMe, nil
	}
}

// NotCommand 匹配尚未被 Core 命令层消费的消息。
func NotCommand[C interface{ CommandConsumed() bool }]() func(C) (bool, error) {
	return func(c C) (bool, error) { return !c.CommandConsumed(), nil }
}

// Check 拒绝注册中的 nil Rule。
func Check[R ~func(C) (bool, error), C any](rules []R) error {
	for i, rule := range rules {
		if rule == nil {
			return fmt.Errorf("rule %d is nil", i+1)
		}
	}
	return nil
}
