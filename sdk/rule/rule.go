// Package rule 组合 Handler 条件，并按事件的 Adapter ID 筛选平台。
package rule

import (
	"slices"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	"github.com/AlonaBot/AlonaBot/sdk"
	"github.com/AlonaBot/AlonaBot/sdk/adapter"
	"github.com/AlonaBot/AlonaBot/sdk/event"
	"github.com/AlonaBot/AlonaBot/sdk/internal/rules"
)

// Any 按顺序返回首个匹配或错误；空列表不匹配，nil 条件在注册收集时被拒绝。
func Any(values ...sdk.Rule) sdk.Rule { return rules.Any(values...) }

// ToMe 匹配标准消息中指向本机器人的消息。
func ToMe() sdk.Rule {
	return rules.ToMe[*sdk.RuleContext](func() string { return event.MessageCreated.Name() })
}

// NotCommand 匹配尚未被 Core 命令层消费的消息。
func NotCommand() sdk.Rule { return rules.NotCommand[*sdk.RuleContext]() }

// FromAdapters 在创建条件时各调用一次构造函数与 Registry，按任一平台 ID 匹配。
// I 由构造器返回类型推导；不同实例类型的构造器分别调用本函数，再通过 Any 组合。
// nil 构造、Adapter 接口或注册表及非法 ID 返回 nil Rule；构造与 Registry 的 panic 原样传播。
func FromAdapters[I adapter.Instance](constructors ...func() adapter.Adapter[I]) sdk.Rule {
	ids := make([]string, 0, len(constructors))
	for _, constructor := range constructors {
		if constructor == nil {
			return nil
		}

		instance := constructor()
		if instance == nil {
			return nil
		}
		registration := instance.Registry()
		if registration == nil {
			return nil
		}
		ids = append(ids, registration.AdapterID())
	}

	return FromAdapterIDs(ids...)
}

// FromAdapterIDs 复制平台 ID 列表，匹配任一 ID；空列表不匹配，非法 ID 在注册收集时报错。
func FromAdapterIDs(ids ...string) sdk.Rule {
	for _, id := range ids {
		if manifest.CheckAdapterID(id) != nil {
			return nil
		}
	}

	ids = slices.Clone(ids)
	return func(c *sdk.RuleContext) (bool, error) {
		event := c.Event()
		return event != nil && slices.Contains(ids, event.AdapterID), nil
	}
}
