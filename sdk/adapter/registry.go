package adapter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sync"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/convert"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// FormatPolicy 补充格式的来源与文本限额；省略字段表示未知。
type FormatPolicy struct {
	Sources          []message.MediaSourceName
	TextLimit        *message.TextLimit
	ButtonLabelLimit *message.TextLimit
}

// MessageBinding 将扩展定义绑定到实例方法。
type MessageBinding[I Instance] struct {
	declaration  ExtensionDeclaration
	bindingError error
	prepare      func(message.Segment) (sendSegment[I], *errcode.Error)
}

// ActionBinding 将动作定义绑定到实例方法。
type ActionBinding[I Instance] struct {
	declaration  ActionDeclaration
	bindingError error
	call         func(I, context.Context, string, json.RawMessage) (json.RawMessage, *errcode.Error)
}

// Registry 保存类型化声明、支持策略与实例方法绑定；运行快照与后续修改分离。
type Registry[I Instance] struct {
	mu         sync.Mutex // 保护注册构造与冻结取样；AdapterID 构造后保持只读。
	descriptor Descriptor
	messages   []MessageBinding[I]
	actions    []ActionBinding[I]
	policies   map[message.FormatKey]FormatPolicy
	check      func(I, context.Context, string, message.Chain) (message.SupportStatus, *errcode.Error)
}

// NewRegistry 创建指定平台和实例类型的注册表。
func NewRegistry[I Instance](adapterID string) *Registry[I] {
	return &Registry[I]{descriptor: Descriptor{AdapterID: adapterID}, policies: make(map[message.FormatKey]FormatPolicy)}
}

// AdapterID 返回构造时固定的平台标识，不冻结声明或建立 Session。
func (r *Registry[I]) AdapterID() string { return r.descriptor.AdapterID }

// Handle 将扩展定义绑定到实例的类型化发送方法。
func Handle[I Instance, T any](definition message.ExtensionDefinition[T], handler func(I, context.Context, string, T) (*message.SendResult, *errcode.Error)) MessageBinding[I] {
	format, err := definition.Descriptor()
	var bindingError error
	if handler == nil {
		bindingError = fmt.Errorf("extension %q version %d has a nil message handler", format.Name, format.Version)
	}
	return MessageBinding[I]{declaration: convert.DeclareExtensionFrom(format, err), bindingError: bindingError, prepare: func(segment message.Segment) (sendSegment[I], *errcode.Error) {
		payload, err := definition.Decode(segment)
		if err != nil {
			return nil, errcode.InvalidArgument.New(err.Error())
		}
		return func(instance I, ctx context.Context, to string) (*message.SendResult, *errcode.Error) {
			return handler(instance, ctx, to, payload)
		}, nil
	}}
}

// HandleAction 将动作定义绑定到实例方法，优先保留结果原文和安全错误。
func HandleAction[I Instance, P, R any](definition ActionDefinition[P, R], handler func(I, context.Context, string, P) (*ActionResult[R], *errcode.Error)) ActionBinding[I] {
	declaration := definition.Declaration()
	var bindingError error
	if handler == nil {
		bindingError = fmt.Errorf("action %q version %d has a nil action handler", declaration.Name(), declaration.Version())
	}
	return ActionBinding[I]{declaration: declaration, bindingError: bindingError, call: func(instance I, ctx context.Context, to string, raw json.RawMessage) (json.RawMessage, *errcode.Error) {
		// 1. 解码参数后调用平台，允许结果与错误同时存在。
		params, err := definition.DecodeParams(raw)
		if err != nil {
			return nil, errcode.InvalidArgument.New(err.Error())
		}
		result, safe := handler(instance, ctx, to, params)
		if result == nil {
			return nil, safe
		}
		if len(result.Raw) > 0 {
			return result.Raw, safe
		}

		// 2. 只有缺少原文时才编码类型化值，编码失败保留已有平台错误。
		encoded, err := definition.EncodeResult(result.Value)
		if err != nil {
			if safe != nil {
				return nil, &errcode.Error{Code: safe.Code, Message: safe.Message + "; encode action result: " + err.Error()}
			}
			return nil, errcode.Internal.New("encode action result: " + err.Error())
		}
		return encoded, safe
	}}
}

// Messages 追加扩展发送绑定。
func (r *Registry[I]) Messages(bindings ...MessageBinding[I]) *Registry[I] {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.messages = append(r.messages, bindings...)
	return r
}

// Support 设置版本 1 标准格式的来源与限额；未知名称或版本在 Freeze 时报告。
func (r *Registry[I]) Support(format message.FormatKey, policy FormatPolicy) *Registry[I] {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.policies[format] = clonePolicy(policy)
	return r
}

// WithCombinations 追加供查询的组合说明，实际约束由 WithCheck 执行。
func (r *Registry[I]) WithCombinations(rules ...message.CombinationRule) *Registry[I] {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, rule := range rules {
		rule.Formats = slices.Clone(rule.Formats)
		rule.ExampleJSON = slices.Clone(rule.ExampleJSON)
		r.descriptor.Combinations = append(r.descriptor.Combinations, rule)
	}
	return r
}

// WithCapabilities 追加平台额外能力声明。
func (r *Registry[I]) WithCapabilities(capabilities ...message.Capability) *Registry[I] {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, capability := range capabilities {
		capability.TextLimit = cloneLimit(capability.TextLimit)
		r.descriptor.Capabilities = append(r.descriptor.Capabilities, capability)
	}
	return r
}

// WithCheck 登记只读组合预检，回调只使用链和已知元数据。
// 回调在决定性元数据缺失时返回 unknown，不读取媒体、不请求平台或写入状态。
func (r *Registry[I]) WithCheck(check func(I, context.Context, string, message.Chain) (message.SupportStatus, *errcode.Error)) *Registry[I] {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.check = check
	return r
}

// Actions 追加平台动作绑定。
func (r *Registry[I]) Actions(bindings ...ActionBinding[I]) *Registry[I] {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.actions = append(r.actions, bindings...)
	return r
}

// Events 追加扩展事件定义。
func (r *Registry[I]) Events(definitions ...EventDefinition) *Registry[I] {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, d := range definitions {
		r.descriptor.Events = append(r.descriptor.Events, d.Declaration())
	}
	return r
}

// Permissions 追加平台权限定义。
func (r *Registry[I]) Permissions(definitions ...PermissionDefinition) *Registry[I] {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, d := range definitions {
		permission := d.Declaration()
		permission.Implies = slices.Clone(permission.Implies)
		r.descriptor.Permissions = append(r.descriptor.Permissions, permission)
	}
	return r
}

// cloneLimit 复制可选文本限额，nil 保留未声明语义。
func cloneLimit(limit *message.TextLimit) *message.TextLimit {
	if limit == nil {
		return nil
	}
	copy := *limit
	return &copy
}

// clonePolicy 复制来源切片及两种可选限额。
func clonePolicy(policy FormatPolicy) FormatPolicy {
	policy.Sources = slices.Clone(policy.Sources)
	policy.TextLimit = cloneLimit(policy.TextLimit)
	policy.ButtonLabelLimit = cloneLimit(policy.ButtonLabelLimit)
	return policy
}

// Bind 持有 Adapter 与注册表，供 SDK 和同进程装配启动独立 Session。
func Bind[I Instance](a Adapter[I]) *boundAdapter[I] {
	b := &boundAdapter[I]{owner: a, registry: a.Registry()}
	b.AdapterDispatch = registry.NewAdapterDispatch(b.checkMessage, b.send, func(rpc string) bool { return b.operations[rpc] }, func(raw any) {
		d := raw.(Descriptor)
		b.fixtureDescriptor = &d
	})
	return b
}

type sendSegment[I Instance] func(I, context.Context, string) (*message.SendResult, *errcode.Error)

type frozenExtension[I Instance] struct {
	schema  *validate.ExtensionSchema
	prepare func(message.Segment) (sendSegment[I], *errcode.Error)
}

type boundAdapter[I Instance] struct {
	registry.AdapterDispatch[Instance]
	owner             Adapter[I]
	registry          *Registry[I]
	once              sync.Once
	descriptor        Descriptor
	freezeError       error
	standards         map[message.FormatKey]func(message.Segment) sendSegment[I]
	operations        map[string]bool // 从静态 I 冻结的标准 RPC 资格，发布后只读。
	extensions        map[message.FormatKey]frozenExtension[I]
	fixtureDescriptor *Descriptor // 仅供同进程测试 Session 使用。
	actions           map[message.FormatKey]ActionBinding[I]
	check             func(I, context.Context, string, message.Chain) (message.SupportStatus, *errcode.Error)
	chain             bool
	definitions       *validate.Definitions
	formats           *pb.MessageDescription
}

// Owner 返回提供构建资源与 HTTP 路由的 Adapter。
func (b *boundAdapter[I]) Owner() any { return b.owner }

// AdapterID 返回注册表所属平台。
func (b *boundAdapter[I]) AdapterID() string { return b.registry.descriptor.AdapterID }

// NewSession 读取当前注册表并创建尚未冻结的独立 Session 绑定。
func (b *boundAdapter[I]) NewSession() *boundAdapter[I] {
	return Bind(b.owner)
}

// Start 启动当前平台的账号实例。
func (b *boundAdapter[I]) Start(ctx context.Context, req StartRequest, core Core) (Instance, error) {
	return b.owner.Start(ctx, req, core)
}

// Freeze 生成本次 Session 的分发表和描述，返回独立的描述副本。
func (b *boundAdapter[I]) Freeze() (*Descriptor, error) {
	b.once.Do(func() {
		// 1. 在锁内获取声明、实现与策略的一致视图。
		r := b.registry
		r.mu.Lock()
		defer r.mu.Unlock()
		d := r.descriptor.clone()
		b.check = r.check
		instance := reflect.TypeFor[I]()
		b.chain = instance.Implements(reflect.TypeFor[ChainSender]())
		b.standards = make(map[message.FormatKey]func(message.Segment) sendSegment[I])
		b.extensions = make(map[message.FormatKey]frozenExtension[I])
		b.actions = make(map[message.FormatKey]ActionBinding[I])

		// 2. 类型化扩展和动作建立本 Session 的分发，并聚合绑定错误。
		bindExtension := func(e ExtensionDeclaration, prepare func(message.Segment) (sendSegment[I], *errcode.Error)) {
			d.Extensions = append(d.Extensions, e)
			schema, err := convert.ResolveExtension(e)
			if err != nil {
				b.freezeError = errors.Join(b.freezeError, err)
			}
			b.extensions[message.FormatKey{Name: e.Name(), Version: e.Version()}] = frozenExtension[I]{schema: schema, prepare: prepare}
		}
		for _, binding := range r.messages {
			b.freezeError = errors.Join(b.freezeError, binding.bindingError)
			bindExtension(binding.declaration, binding.prepare)
		}
		if b.fixtureDescriptor != nil {
			for _, e := range b.fixtureDescriptor.Extensions {
				bindExtension(e, nil)
			}
		}
		for _, binding := range r.actions {
			b.freezeError = errors.Join(b.freezeError, binding.bindingError)
			a := binding.declaration
			d.Actions = append(d.Actions, a)
			b.actions[message.FormatKey{Name: a.Name(), Version: a.Version()}] = binding
		}

		// 3. 从静态实例方法集推导标准格式，校验后同时发布描述与分发。
		b.freezeError = errors.Join(b.freezeError, b.standardFormats(&d, r.policies, instance))
		if b.fixtureDescriptor != nil {
			b.applyFixtureFormats(&d)
		}
		for _, format := range d.Formats {
			if slices.Contains(format.Sources, message.SourcePlatformFile) {
				b.freezeError = errors.Join(b.freezeError, fmt.Errorf("message format %q declares platform_file, which is reserved for Core", format.Name))
			}
		}
		b.descriptor = d
		b.formats = &pb.MessageDescription{Formats: convert.MessageFormatsToProto(d.Formats)}
		b.freezeError = errors.Join(b.freezeError, d.Validate())
		if b.freezeError == nil {
			descriptor, err := convert.DescriptorToProto(&convert.Descriptor{AdapterID: d.AdapterID, Formats: d.Formats, Combinations: d.Combinations, Capabilities: d.Capabilities, Extensions: d.Extensions, Permissions: d.Permissions, Events: d.Events, Actions: d.Actions})
			if err != nil {
				b.freezeError = err
				return
			}
			b.definitions, b.freezeError = validate.CompileDefinitions(descriptor)
		}
	})
	if b.freezeError != nil {
		return nil, b.freezeError
	}
	d := b.descriptor.clone()
	return &d, nil
}

// Action 按动作名称与版本调用绑定的方法。
func (b *boundAdapter[I]) Action(instance Instance, ctx context.Context, to, name string, version uint32, raw json.RawMessage) (json.RawMessage, *errcode.Error) {
	binding, ok := b.actions[message.FormatKey{Name: name, Version: version}]
	if !ok {
		return nil, errcode.Unsupported.New("adapter action is not declared")
	}
	return binding.call(instance.(I), ctx, to, raw)
}

// applyFixtureFormats 保留测试作者声明的状态和元数据，共用同一份格式描述与分发表。
func (b *boundAdapter[I]) applyFixtureFormats(d *Descriptor) {
	configured := b.fixtureDescriptor.clone().Formats
	for i := range configured {
		if configured[i].Status == "" {
			configured[i].Status = message.SupportUnknown
		}
	}
	d.Formats = slices.DeleteFunc(d.Formats, func(standard message.MessageFormat) bool {
		return slices.ContainsFunc(configured, func(format message.MessageFormat) bool {
			return format.Name == standard.Name && format.Version == standard.Version
		})
	})
	d.Formats = append(d.Formats, configured...)
}
