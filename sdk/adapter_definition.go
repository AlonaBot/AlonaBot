package sdk

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"

	"github.com/AlonaBot/AlonaBot/sdk/adapter"
	"github.com/AlonaBot/AlonaBot/sdk/internal/convert"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// AdapterEventDefinition 绑定扩展事件的名称、版本与载荷类型。
type AdapterEventDefinition[T any] struct {
	name    string
	version uint32
}

// DefineAdapterEvent 定义平台扩展事件，T 须为结构体。
func DefineAdapterEvent[T any](name string, version uint32) AdapterEventDefinition[T] {
	return AdapterEventDefinition[T]{name: name, version: version}
}

// Declaration 推导事件的注册声明。
func (d AdapterEventDefinition[T]) Declaration() adapter.EventDeclaration {
	return convert.DeclareEvent[T](d.name, d.version)
}

// Subscription 返回与定义身份和载荷一致的订阅类型。
func (d AdapterEventDefinition[T]) Subscription() EventType {
	return EventType{name: d.name, payload: reflect.TypeFor[*T](), version: d.version, adapter: true}
}

// New 编码载荷并设置事件类型，保留基础事件的其他字段。
func (d AdapterEventDefinition[T]) New(base message.Event, payload T) (*message.Event, error) {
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
func (d AdapterEventDefinition[T]) Decode(event *message.Event) (T, error) {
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

// PermissionReference 提供权限名集合，供定义声明隐含关系。
type PermissionReference interface{ Names() []string }

// PermissionDefinition 绑定平台权限名称、隐含关系与文案键。
type PermissionDefinition struct{ declaration adapter.PermissionDeclaration }

// DefinePermission 定义平台权限，默认以完整权限名作为文案键。
func DefinePermission(name string) PermissionDefinition {
	return PermissionDefinition{declaration: adapter.PermissionDeclaration{Name: name, LabelKey: name}}
}

// Implies 返回追加隐含权限后的定义副本。
func (d PermissionDefinition) Implies(permissions ...PermissionReference) PermissionDefinition {
	d.declaration.Implies = slices.Clone(d.declaration.Implies)
	for _, permission := range permissions {
		d.declaration.Implies = append(d.declaration.Implies, permission.Names()...)
	}
	return d
}

// LabelKey 返回设置文案键后的定义副本。
func (d PermissionDefinition) LabelKey(key string) PermissionDefinition {
	d.declaration.LabelKey = key
	return d
}

// Names 返回权限名称的独立副本。
func (d PermissionDefinition) Names() []string { return []string{d.declaration.Name} }

// Permission 返回供插件权限检查使用的权限集合。
func (d PermissionDefinition) Permission() Permission { return PermissionName(d.declaration.Name) }

// Declaration 返回独立的权限注册声明。
func (d PermissionDefinition) Declaration() adapter.PermissionDeclaration {
	declaration := d.declaration
	declaration.Implies = slices.Clone(declaration.Implies)
	return declaration
}
