// Package development 准备开发组件启动描述、工程产物与离线验证。
package development

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"reflect"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	"github.com/AlonaBot/AlonaBot/internal/core/component/launch"
	"github.com/AlonaBot/AlonaBot/internal/shared/componentresources"
	"github.com/AlonaBot/AlonaBot/internal/shared/inproc"
	"github.com/AlonaBot/AlonaBot/sdk"
	"github.com/AlonaBot/AlonaBot/sdk/adapter"
)

// Component 保留开发组件的角色与装配资源，由对应的构造函数生成。
type Component struct {
	root    *sdk.Plugin
	adapter interface {
		Owner() any
		inproc.AdapterSource
		AdapterID() string
	}
	runAdapter      func(*inproc.Launch) error
	role            manifest.Role
	binding         componentresources.Binding
	explicitBinding bool
}

// PluginComponent 登记由生成资源确定身份的开发插件或唯一 Agent。
func PluginComponent(root *sdk.Plugin) Component {
	return Component{root: root, role: manifest.RolePlugin}
}

// AdapterComponent 登记由生成资源确定身份的开发 Adapter。
func AdapterComponent[I adapter.Instance](a adapter.Adapter[I]) Component {
	binding := adapter.Bind(a)
	return Component{
		adapter: binding,
		runAdapter: func(l *inproc.Launch) error {
			return inproc.Entrypoints[sdk.Plugin]().Adapter(binding.NewSession(), l)
		},
		role: manifest.RoleAdapter,
	}
}

// WithResources 为组件装配显式指定构建资源；空入口沿用组件自身的入口。
func (c Component) WithResources(binding componentresources.Binding) Component {
	c.binding, c.explicitBinding = binding, true
	return c
}

// Resolve 核对 SDK 对象和构建资源，绑定每次启动使用的 SDK 入口。
func (entry Component) Resolve() (launch.Development, error) {
	// 1. 明确 SDK 构造对象和其生成资源的身份。
	var object any = entry.root
	if entry.role == manifest.RoleAdapter {
		object = entry.adapter.Owner()
	}
	if object == nil || (reflect.ValueOf(object).Kind() == reflect.Pointer && reflect.ValueOf(object).IsNil()) {
		return launch.Development{}, fmt.Errorf("component %T is nil", object)
	}
	runner := inproc.Entrypoints[sdk.Plugin]()
	var pkgPath string
	if entry.role == manifest.RoleAdapter {
		pkgPath = inproc.AdapterEntry(object)
	} else {
		pkgPath = inproc.PluginEntry(entry.root)
	}
	binding := entry.binding
	if !entry.explicitBinding {
		var err error
		if entry.role == manifest.RoleAdapter {
			binding, err = inproc.AdapterDeclaration(entry.adapter).BindingFor(pkgPath, manifest.RoleAdapter, entry.adapter.AdapterID())
		} else {
			binding, err = runner.PluginResources(entry.root, pkgPath)
		}
		if err != nil {
			return launch.Development{}, err
		}
	}
	if binding.Entry == "" {
		binding.Entry = pkgPath
	}
	if len(binding.Resources.Manifest) == 0 {
		return launch.Development{}, fmt.Errorf("component %T has no project manifest", object)
	}
	parsed, err := manifest.ParseProject(binding.Resources.Manifest)
	if err != nil {
		if binding.DefaultID != "" {
			err = fmt.Errorf("project manifest with default component ID %q; set component.Metadata.ID to override it: %w", binding.DefaultID, err)
		}
		return launch.Development{}, fmt.Errorf("component %T: %w", object, errors.Join(binding.Resources.Err, err))
	}

	// 2. 校验角色与实例声明，再提供一次启动只创建一个 Session 的回调。
	m := parsed.Manifest
	if entry.role == manifest.RolePlugin && m.Role == manifest.RoleAgent {
		entry.role = manifest.RoleAgent
	}
	var adapterID string
	if entry.role == manifest.RoleAdapter {
		adapterID = entry.adapter.AdapterID()
	}
	if err := componentresources.CheckIdentity(m, entry.role, adapterID); err != nil {
		return launch.Development{}, errors.Join(binding.Resources.Err, err)
	}
	if entry.role == manifest.RoleAdapter && binding.Resources.InferSchemas && binding.Resources.AdapterConfigSchema == nil {
		binding.Resources.AdapterConfigSchema = []byte("{}")
	}
	if err := validateResources(parsed, binding.Resources); err != nil {
		return launch.Development{}, errors.Join(binding.Resources.Err, err)
	}
	run := func(launch *inproc.Launch) error {
		if entry.role == manifest.RoleAdapter {
			return entry.runAdapter(launch)
		}
		return runner.Plugin(entry.root, launch)
	}
	return launch.Development{Manifest: m, Binding: binding, RunInProcess: run}, nil
}

// BuiltinAdapter 为没有工程目录的内置 Adapter 提供本次运行的资源与 SDK 回调。
func BuiltinAdapter[I adapter.Instance](a adapter.Adapter[I], packageID string) launch.DevelopmentSource {
	component := AdapterComponent(a)
	return func() (launch.Development, error) {
		id := component.adapter.AdapterID()
		raw, err := json.Marshal(map[string]string{"id": packageID, "name": packageID,
			"version": "0.1.0", "source": "builtin/" + id, "role": string(manifest.RoleAdapter), "adapter_id": id})
		if err != nil {
			return launch.Development{}, err
		}
		return component.WithResources(componentresources.Binding{
			Resources: componentresources.Resources{Manifest: raw, AdapterConfigSchema: []byte("{}")},
		}).Resolve()
	}
}

// validateResources 报告 manifest 警告，并核对 Adapter 的实例配置声明。
func validateResources(parsed *manifest.Result, resources componentresources.Resources) error {
	m := parsed.Manifest
	for _, warning := range parsed.Warnings {
		slog.Warn(fmt.Sprintf("Component %s has a project manifest warning: %s", m.ID, warning), "plugin_id", m.ID, "warning", warning)
	}
	for _, name := range m.Pages.Files() {
		if resources.PageRoot == nil {
			return fmt.Errorf("missing page filesystem for %q", name)
		}
		info, err := componentresources.StaticStat(resources.PageRoot, name)
		if err != nil {
			return fmt.Errorf("page file %q: %w", name, err)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("page file %q is not a regular file", name)
		}
	}
	if m.Role == manifest.RoleAdapter {
		_, problems := configschema.Parse(resources.AdapterConfigSchema)
		if len(problems) != 0 {
			return fmt.Errorf("adapter %s instance schema: %v", m.ID, problems)
		}
	}
	return nil
}
