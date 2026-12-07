// Package button 声明与登记类型化按钮动作，编码按钮值并在点击时解码。
//
// 包的组成：[Define] 创建绑定值类型的 [Action]，[On] 返回普通按钮的 [Builder]。
// [Builder.Continue] 转为 [ContinuationBuilder]，让按钮回调在独立延续中执行。
package button

import (
	"encoding/json"
	"reflect"

	"github.com/AlonaBot/AlonaBot/sdk"
	"github.com/AlonaBot/AlonaBot/sdk/internal/messagecodec"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	permissionapi "github.com/AlonaBot/AlonaBot/sdk/permission"
)

// Action 将动作名与按钮值的 Go 类型绑定。
type Action[T any] struct {
	name    string
	version uint32
}

var (
	_ sdk.Builder[func(*sdk.EventContext, int) error]        = (*Builder[int])(nil)
	_ sdk.Builder[func(*sdk.ContinuationContext, int) error] = (*ContinuationBuilder[int])(nil)
)

// Define 声明按钮动作；值类型实现 SchemaVersion 时使用该版本，否则为 1。
func Define[T any](name string) Action[T] {
	version := uint32(1)
	var value T
	if v, ok := any(value).(interface{ SchemaVersion() uint32 }); ok && reflect.TypeFor[T]().Kind() != reflect.Pointer {
		version = v.SchemaVersion()
	}
	return Action[T]{name: name, version: version}
}

// Button 编码按钮值；编码错误保留到 Send 发出请求前报告。
func (a Action[T]) Button(label string, value T) message.Button {
	encoded, err := json.Marshal(value)
	return messagecodec.NewButton(a.name, label, string(encoded), err)
}

// On 开始构建 button.clicked 路由，route_id 固定为 button. 加动作名。
func On[T any](r sdk.Registrar, a Action[T]) *Builder[T] {
	scope := registry.For(r)
	event, set, setContinuation := scope.Button(a.name, a.version)
	return &Builder[T]{event: event.(*sdk.EventBuilder), set: set, setContinuation: setContinuation}
}

// Builder 收集带类型的按钮回调，Handle 结束构建。
type Builder[T any] struct {
	event           *sdk.EventBuilder
	set             func(func(string) (any, error), func(*sdk.EventContext, any) error)
	setContinuation func(func(string) (any, error), func(*sdk.ContinuationContext, any) error)
}

// Priority 设置路由优先级。
func (b *Builder[T]) Priority(p int32) *Builder[T] {
	b.event.Priority(p)
	return b
}

// Permission 设置每次点击所需的权限。
func (b *Builder[T]) Permission(p permissionapi.Permission) *Builder[T] {
	b.event.Permission(p)
	return b
}

// Rule 按调用与参数顺序追加按钮回调条件。
func (b *Builder[T]) Rule(rules ...sdk.Rule) *Builder[T] {
	b.event.Rule(rules...)
	return b
}

// Continue 让按钮 Handler 在独立的延续调用中执行。
func (b *Builder[T]) Continue() *ContinuationBuilder[T] {
	b.event.Continue()
	return &ContinuationBuilder[T]{b}
}

// ContinuationBuilder 登记在延续调用中执行的类型化按钮回调。
type ContinuationBuilder[T any] struct{ *Builder[T] }

// Priority 设置延续按钮路由的优先级。
func (b *ContinuationBuilder[T]) Priority(p int32) *ContinuationBuilder[T] {
	b.Builder.Priority(p)
	return b
}

// Permission 设置延续按钮每次点击所需的权限。
func (b *ContinuationBuilder[T]) Permission(p permissionapi.Permission) *ContinuationBuilder[T] {
	b.Builder.Permission(p)
	return b
}

// Rule 按顺序追加延续按钮在原始调用期间检查的条件。
func (b *ContinuationBuilder[T]) Rule(rules ...sdk.Rule) *ContinuationBuilder[T] {
	b.Builder.Rule(rules...)
	return b
}

// Handle 登记接收延续上下文与解码后按钮值的处理函数。
func (b *ContinuationBuilder[T]) Handle(h func(*sdk.ContinuationContext, T) error) {
	decode := func(raw string) (any, error) {
		var value T
		err := json.Unmarshal([]byte(raw), &value)
		return value, err
	}
	if h == nil {
		b.setContinuation(decode, nil)
		b.event.Handle(nil)
		return
	}
	b.setContinuation(decode, func(c *sdk.ContinuationContext, value any) error { return h(c, value.(T)) })
	b.event.Handle(func(*sdk.ContinuationContext) error { return nil })
}

// Handle 登记接收解码后按钮值的处理函数。
func (b *Builder[T]) Handle(h func(*sdk.EventContext, T) error) {
	decode := func(raw string) (any, error) {
		var value T
		err := json.Unmarshal([]byte(raw), &value)
		return value, err
	}
	if h == nil {
		b.set(decode, nil)
		b.event.Handle(nil)
		return
	}
	b.set(decode, func(c *sdk.EventContext, value any) error { return h(c, value.(T)) })
	b.event.Handle(func(*sdk.EventContext) error { return nil })
}
