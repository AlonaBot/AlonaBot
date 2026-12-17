package plugintest

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/AlonaBot/AlonaBot/internal/componentresources"
	"github.com/AlonaBot/AlonaBot/sdk"
	"github.com/AlonaBot/AlonaBot/sdk/adapter"
	"github.com/AlonaBot/AlonaBot/sdk/llm"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// builder 汇总一次插件测试的启动设置。
type builder struct {
	registrations  []func(*builder) // Start 按调用顺序解析声明，遇到首个错误即结束测试。
	clock          *Clock
	instances      []InstanceConfig
	defaults       map[string]string
	behavior       Behavior
	t              testing.TB
	plugins        []*sdk.Plugin
	bindings       map[*sdk.Plugin]componentresources.Binding // 显式资源留在本次套件内。
	configs        map[*sdk.Plugin]string
	admins         []string
	platformAdmins []string
	allowed        map[*sdk.Plugin][]string
	capabilities   []string
	adapterID      string
	platforms      map[string]*testPlatform
	llmHandler     func(context.Context, llm.Request) (llm.Response, error)
}

// New 创建测试套件的建造者。调用 Start 装配 Core 与已登记的插件。
//
//	h := plugintest.New(t).Plugin(p).Config(p, cfg).Admin("owner").Start()
func New(t testing.TB) *builder {
	return &builder{
		t: t, configs: make(map[*sdk.Plugin]string), allowed: make(map[*sdk.Plugin][]string),
		capabilities: []string{"message.send", "message.markdown", "message.album", "message.reference", "message.buttons", "message.forward", "message.edit"},
		adapterID:    AdapterID,
	}
}

// LLM 登记经真实 Agent Service 调用的生成替身；多次设置时最后一个生效。
// handler 为 nil 时 Start 在启动组件前使测试失败。
func (o *builder) LLM(handler func(ctx context.Context, req llm.Request) (llm.Response, error)) *builder {
	o.registrations = append(o.registrations, func(o *builder) {
		if handler == nil {
			o.t.Fatal("LLM handler must not be nil")
		}
		o.llmHandler = handler
	})
	return o
}

// Plugin 登记被测插件，可多次使用。
func (o *builder) Plugin(p *sdk.Plugin) *builder {
	o.plugins = append(o.plugins, p)
	return o
}

// Config 设置 Start 写入测试临时目录中 plugins/<id>/config.json 的内容。
// 同一插件以最后一次设置为准。
func (o *builder) Config(p *sdk.Plugin, configJSON string) *builder {
	o.configs[p] = configJSON
	return o
}

// Admin 将用户登记为当前测试 Adapter 的 Core Admin。
func (o *builder) Admin(userID string) *builder {
	o.admins = append(o.admins, userID)
	return o
}

// AllowedInstances 收紧插件的发信许可；空列表拒绝全部实例。
func (o *builder) AllowedInstances(p *sdk.Plugin, instanceIDs ...string) *builder {
	o.allowed[p] = slices.Clone(instanceIDs)
	return o
}

// Capabilities 替换测试实例的缺省能力。
func (o *builder) Capabilities(names ...string) *builder {
	o.capabilities = slices.Clone(names)
	return o
}

type testPlatform struct {
	descriptor adapter.Descriptor
	actions    []adapter.ActionBinding[*testInstance]
	messages   []message.Registration
}

// platform 取得或创建指定平台在本次启动中的测试声明。
func (o *builder) platform(id string) *testPlatform {
	p := o.platforms[id]
	if p == nil {
		p = new(testPlatform)
		o.platforms[id] = p
	}
	return p
}

// Adapter 选择缺省平台并在 Start 时解析测试使用的平台定义或声明。
func (o *builder) Adapter(id string, definitions ...any) *builder {
	o.registrations = append(o.registrations, func(o *builder) {
		o.adapterID = id
		p := o.platform(id)
		p.descriptor = adapter.Descriptor{AdapterID: id}
		p.messages = nil
		for _, definition := range definitions {
			switch d := definition.(type) {
			case adapter.PermissionDefinition:
				p.descriptor.Permissions = append(p.descriptor.Permissions, d.Declaration())
			case adapter.EventDefinition:
				p.descriptor.Events = append(p.descriptor.Events, d.Declaration())
			case adapter.PermissionDeclaration:
				p.descriptor.Permissions = append(p.descriptor.Permissions, d)
			case adapter.EventDeclaration:
				p.descriptor.Events = append(p.descriptor.Events, d)
			case message.Registration:
				p.messages = append(p.messages, d)
			case adapter.ExtensionDeclaration:
				p.descriptor.Extensions = append(p.descriptor.Extensions, d)
			case adapter.ActionDeclaration:
				p.descriptor.Actions = append(p.descriptor.Actions, d)
			default:
				o.t.Fatalf("unsupported Adapter definition %T", definition)
			}
		}
	})
	return o
}

// AdminOn 将用户登记为指定平台的 Core Admin。
func (o *builder) AdminOn(adapterID, userID string) *builder {
	o.platformAdmins = append(o.platformAdmins, adapterID+":"+userID)
	return o
}

// Action 在 Start 时绑定平台动作定义，响应由 Operations 的 Action 回调提供。
func (o *builder) Action(definition adapter.ActionDefinition) *builder {
	o.registrations = append(o.registrations, func(o *builder) {
		d := definition.Declaration()
		platform, _, ok := strings.Cut(d.Name(), ".")
		if !ok {
			o.t.Fatalf("adapter action %q is missing its platform prefix", d.Name())
		}
		p := o.platform(platform)
		p.actions = append(p.actions, fixtureAction{d})
	})
	return o
}
