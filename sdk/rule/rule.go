// Package rule 组合 Handler 条件，并按事件的 Adapter ID 筛选平台。
package rule

import (
	"reflect"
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
	return rules.ToMe[*sdk.RuleContext](func() event.Type { return event.MessageCreated })
}

// NotCommand 匹配尚未被 Core 命令层消费的消息。
func NotCommand() sdk.Rule { return rules.NotCommand[*sdk.RuleContext]() }

// FromAdapters 在创建条件时各调用一次构造函数与 Descriptor，按任一平台 ID 匹配。
// nil 构造、对象或描述及非法 ID 生成 nil Rule，由注册收集报告；构造与描述的 panic 原样传播。
func FromAdapters(constructors ...func() adapter.Adapter) sdk.Rule {
	ids := make([]string, 0, len(constructors))
	for _, constructor := range constructors {
		if constructor == nil {
			return nil
		}

		instance := constructor()
		if instance == nil {
			return nil
		}
		value := reflect.ValueOf(instance)
		switch value.Kind() {
		case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
			if value.IsNil() {
				return nil
			}
		}

		descriptor := instance.Descriptor()
		if descriptor == nil {
			return nil
		}
		ids = append(ids, descriptor.AdapterID)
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
