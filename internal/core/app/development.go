package app

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/AlonaBot/AlonaBot/internal/core/component/catalog"
	"github.com/AlonaBot/AlonaBot/internal/core/component/launch"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
)

// loadDevelopmentComponents 读取并核对开发组件，记录开发模式和开发 Adapter 的归属。
func (s *startup) loadDevelopmentComponents() error {
	o, c := s.options, s.core
	var problems []error

	// 1. 拒绝内置 Adapter 与配置文件之间的实例归属冲突，再调用组件来源。
	for id := range o.RuntimeAdapters {
		if len(s.configuration.Adapters[id].Instances) != 0 {
			problems = append(problems, fmt.Errorf("runtime adapter_id %s conflicts with configured instances", id))
		}
	}

	// 2. 按登记顺序读取开发描述，沿用本次传输覆盖与启动错误分类。
	components := make([]launch.Development, 0, len(o.Components))
	c.developmentMode = o.DevelopmentMode || s.webUI != nil
	for _, source := range o.Components {
		entry, err := source()
		if err != nil {
			if len(o.RuntimeAdapters) != 0 {
				err = startupUsage(err)
			}
			problems = append(problems, err)
			continue
		}
		entry.Stdio = o.Stdio
		components = append(components, entry)
		_, builtin := o.RuntimeAdapters[entry.Manifest.AdapterID]
		if !builtin || entry.RunInProcess == nil {
			c.developmentMode = true
		}
	}

	// 3. 记录开发 Adapter，预装阶段据此保留平台配置。
	c.developmentAdapters = make(map[string]string)
	for _, entry := range components {
		if entry.Manifest.Role == component.RoleAdapter {
			c.developmentAdapters[entry.Manifest.AdapterID] = entry.Manifest.ID
		}
	}
	s.components = components
	return errors.Join(problems...)
}

// validateComponents 核对开发描述之间及其与现有安装的身份，拒绝重复或冲突的组件声明。
func validateComponents(components []launch.Development, installs []component.Install) error {
	ids := make(map[string]bool)
	adapters := make(map[string]bool)
	agent := false
	for _, entry := range components {
		m := entry.Manifest
		if ids[m.ID] {
			return fmt.Errorf("duplicate component ID %s", m.ID)
		}
		ids[m.ID] = true

		if m.Role == component.RoleAgent {
			if agent {
				return fmt.Errorf("duplicate agent component %s", m.ID)
			}
			agent = true
		}

		if m.AdapterID != "" {
			if adapters[m.AdapterID] {
				return fmt.Errorf("duplicate adapter_id %s", m.AdapterID)
			}
			adapters[m.AdapterID] = true
		}

		// 开发组件只能替换同角色、同平台的开发安装，不能占用正式安装或其他实例的身份。
		for _, installed := range installs {
			if installed.Uninstalled {
				continue
			}
			if installed.PluginID == m.ID {
				if installed.Source != component.DevelopmentSource || installed.Role != m.Role || installed.AdapterID != m.AdapterID {
					return fmt.Errorf("component %s conflicts with installed component", m.ID)
				}
			} else if m.AdapterID != "" && installed.AdapterID == m.AdapterID {
				return fmt.Errorf("adapter_id %s conflicts with installed component %s", m.AdapterID, installed.PluginID)
			} else if m.Role == component.RoleAgent && installed.Role == component.RoleAgent {
				return fmt.Errorf("agent conflicts with installed component %s", installed.PluginID)
			}
		}
	}

	return nil
}

// startDevelopmentComponents 启动显式登记的开发组件；任一启动失败时由调用方清理已运行组件。
func (c *Core) startDevelopmentComponents(ctx context.Context, components []launch.Development, blocked []string) error {
	controller := c.assembly.slots

	// 1. 开发 Adapter 先完成 REGISTER，依赖检查才能读取真实的扩展与动作声明。
	for i := range components {
		if components[i].Manifest.Role != component.RoleAdapter {
			continue
		}
		if id := components[i].Manifest.ID; slices.Contains(blocked, id) {
			return fmt.Errorf("start %s: old process may still be running", id)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := controller.StartDevelopment(ctx, components[i]); err != nil {
			return fmt.Errorf("start %s: %w", components[i].Manifest.ID, err)
		}
	}

	// 2. 校验其余开发组件的依赖，再按登记顺序启动。
	for i := range components {
		if components[i].Manifest.Role == component.RoleAdapter {
			continue
		}
		if id := components[i].Manifest.ID; slices.Contains(blocked, id) {
			return fmt.Errorf("start %s: old process may still be running", id)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		installed, err := catalog.InstalledDependencies(ctx, c.store.Component)
		if err != nil {
			return err
		}
		// 同次运行的开发插件与 Agent 都参与版本检查，保留目录参数的先后自由。
		for _, entry := range components {
			if entry.Manifest.Role != component.RoleAdapter {
				installed.Plugins[entry.Manifest.ID] = entry.Manifest.Version
			}
		}
		if err := catalog.CheckDependencies(components[i].Manifest, installed); err != nil {
			return fmt.Errorf("start %s: %w", components[i].Manifest.ID, err)
		}
		if err := controller.StartDevelopment(ctx, components[i]); err != nil {
			return fmt.Errorf("start %s: %w", components[i].Manifest.ID, err)
		}
	}
	return nil
}

// RestartDevelopment 用当前描述重启，或在身份、依赖核对后原子切换到已构建的描述。
func (c *Core) RestartDevelopment(ctx context.Context, id string, replacement *launch.Development) error {
	return c.assembly.slots.DoReload(ctx, id, func(ctx context.Context) error {
		entry, ok := c.assembly.slots.Registry.Development(id)
		if !ok {
			return fmt.Errorf("component %s is not a development component", id)
		}
		if replacement != nil {
			next := replacement.Manifest
			if next.ID != id || next.Role != entry.Manifest.Role || next.AdapterID != entry.Manifest.AdapterID {
				return fmt.Errorf("development component identity changed: %s", id)
			}
			entry = *replacement
			entry.Stdio = c.stdio
		}
		// 先核对新描述的运行依赖，核对失败时保留旧 Session。
		installed, err := catalog.InstalledDependencies(ctx, c.store.Component)
		if err != nil {
			return err
		}
		if err := catalog.CheckDependencies(entry.Manifest, installed); err != nil {
			return err
		}
		return c.assembly.slots.Restart(ctx, entry)
	})
}

// RestartInstance 只重新准备并启动开发 Adapter 的指定实例。
func (c *Core) RestartInstance(ctx context.Context, adapterID, instanceID string) error {
	return c.assembly.slots.Queue.Do(ctx, func(ctx context.Context) error {
		id, ok := c.developmentAdapters[adapterID]
		if !ok {
			return fmt.Errorf("adapter %s is not a development component", adapterID)
		}
		if err := c.reloadSettings(); err != nil {
			return err
		}
		return c.assembly.slots.Instances.RestartInstance(ctx, id, instanceID)
	})
}
