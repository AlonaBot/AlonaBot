package event

import (
	"encoding/json"
	"fmt"

	"github.com/AlonaBot/AlonaBot/sdk/internal/convert"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// Declaration 保留扩展事件注册声明的类型身份。
type Declaration = convert.EventDeclaration

// Definition 绑定扩展事件的名称、版本与载荷类型。
type Definition[T any] struct {
	name    string
	version uint32
}

// Define 定义平台扩展事件，T 须为结构体。
func Define[T any](name string, version uint32) Definition[T] {
	return Definition[T]{name: name, version: version}
}

// Declaration 推导事件的注册声明。
func (d Definition[T]) Declaration() Declaration {
	return convert.DeclareEvent[T](d.name, d.version)
}

// Subscription 返回与定义身份和载荷一致的订阅类型。
func (d Definition[T]) Subscription() Type {
	return AdapterEvent[T](d.name, d.version)
}

// New 编码载荷并设置事件类型，保留基础事件的其他字段。
func (d Definition[T]) New(base message.Event, payload T) (*message.Event, error) {
	// 1. 编码类型化载荷并保留编码失败原因。
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("encode adapter event %q: %w", d.name, err)
	}

	// 2. 设置事件身份，基础事件的其余字段保持原值。
	base.Type = d.name
	base.Payload = &message.AdapterEventPayload{Version: d.version, PayloadJSON: string(raw)}
	return &base, nil
}

// Decode 核对事件名称与版本并解码载荷。
func (d Definition[T]) Decode(event *message.Event) (T, error) {
	// 1. 核对外部事件的名称与载荷版本。
	var value T
	if event == nil || event.Type != d.name {
		return value, fmt.Errorf("adapter event does not match %q", d.name)
	}
	payload, ok := event.Payload.(*message.AdapterEventPayload)
	if !ok || payload == nil || payload.Version != d.version {
		return value, fmt.Errorf("adapter event %q payload version does not match %d", d.name, d.version)
	}

	// 2. 按定义类型读取载荷。
	if err := json.Unmarshal([]byte(payload.PayloadJSON), &value); err != nil {
		return value, fmt.Errorf("decode adapter event %q: %w", d.name, err)
	}
	return value, nil
}
