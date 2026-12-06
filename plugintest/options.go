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
)

// Option 配置一次插件测试套件启动。
type Option func(*options)

type options struct {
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

// LLM 登记经真实 Agent Service 调用的生成替身；多次设置时最后一个生效。
// handler 为 nil 时 Start 在启动组件前使测试失败。
func LLM(handler func(ctx context.Context, req llm.Request) (llm.Response, error)) Option {
	return func(o *options) {
		if handler == nil {
			o.t.Fatal("LLM handler must not be nil")
		}
		o.llmHandler = handler
	}
}

// Plugin 登记被测插件，可多次使用。
func Plugin(p *sdk.Plugin) Option {
	return func(o *options) { o.plugins = append(o.plugins, p) }
}

// Config 写入插件开发目录中的 config.json。
func Config(p *sdk.Plugin, configJSON string) Option {
	return func(o *options) { o.configs[p] = configJSON }
}

// Admin 将用户登记为当前测试 Adapter 的 Core Admin。
func Admin(userID string) Option {
	return func(o *options) { o.admins = append(o.admins, userID) }
}

// AllowedInstances 收紧插件的发信许可；空列表拒绝全部实例。
func AllowedInstances(p *sdk.Plugin, instanceIDs ...string) Option {
	ids := slices.Clone(instanceIDs)
	return func(o *options) { o.allowed[p] = ids }
}

// Capabilities 替换测试实例的缺省能力。
func Capabilities(names ...string) Option {
	names = slices.Clone(names)
	return func(o *options) { o.capabilities = names }
}

type testPlatform struct {
	descriptor adapter.Descriptor
	actions    []adapter.ActionBinding[*testInstance]
}

// platform 取得或创建指定平台的测试声明，供选项构造阶段追加定义。
func (o *options) platform(id string) *testPlatform {
	p := o.platforms[id]
	if p == nil {
		p = new(testPlatform)
		o.platforms[id] = p
	}
	return p
}

// Adapter 选择缺省平台并登记测试使用的平台定义或声明。
func Adapter(id string, definitions ...any) Option {
	return func(o *options) {
		o.adapterID = id
		p := o.platform(id)
		p.descriptor = adapter.Descriptor{AdapterID: id}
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
			case adapter.ExtensionDeclaration:
				p.descriptor.Extensions = append(p.descriptor.Extensions, d)
			case adapter.ActionDeclaration:
				p.descriptor.Actions = append(p.descriptor.Actions, d)
			default:
				o.t.Fatalf("unsupported Adapter definition %T", definition)
			}
		}
	}
}

// AdminOn 将用户登记为指定平台的 Core Admin。
func AdminOn(adapterID, userID string) Option {
	return func(o *options) { o.platformAdmins = append(o.platformAdmins, adapterID+":"+userID) }
}

// Action 绑定平台动作定义，响应由 Operations 的 Action 回调提供。
func Action[P, R any](definition adapter.ActionDefinition[P, R]) Option {
	return func(o *options) {
		d := definition.Declaration()
		platform, _, ok := strings.Cut(d.Name(), ".")
		if !ok {
			o.t.Fatalf("adapter action %q is missing its platform prefix", d.Name())
		}
		p := o.platform(platform)
		p.actions = append(p.actions, bindFixtureAction(definition))
	}
}
