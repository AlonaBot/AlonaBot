package app

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/AlonaBot/AlonaBot/internal/core/policy"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
)

// ReloadSettings 重新读取 core_config.json，更新 Core Admin、缺省实例和日志级别；命令前缀立即读取新值，
// default_locale 在之后建立的 Session 生效。与其他管理操作串行，组件保持运行。
func (c *Core) ReloadSettings(ctx context.Context) error {
	return c.assembly.slots.Queue.Do(ctx, func(context.Context) error { return c.reloadSettings() })
}

// reloadSettings 读取磁盘设置并发布本次 Core 的实际生效值。
func (c *Core) reloadSettings() error {
	if _, err := c.assembly.settings.Reload(); err != nil {
		return err
	}
	// 管理操作可能已通过 Settings.Update 发布快照，仍须同步实际权限。
	configuration := c.assembly.settings.Settings()
	c.applySettings(configuration)
	return nil
}

// applySettings 把配置快照发布到本次 Core 的日志、权限及默认实例。
func (c *Core) applySettings(configuration settings.Settings) {
	c.assembly.router.CommandsChanged()
	var admins []policy.Admin
	for _, admin := range configuration.Admins {
		admins = append(admins, policy.Admin{AdapterID: admin.AdapterID, UserID: admin.UserID})
	}
	c.assembly.policy.SetAdmins(admins)
	c.assembly.slots.Instances.SetAdapterDefaults()
	level := configuration.LogLevel
	if c.logLevel != nil {
		level = *c.logLevel
	}
	c.output.Levels().SetGlobal(level)
}

// applyOverrides 核对代码配置的目标，然后发布本次运行的账号和入口地址。
func (s *startup) applyOverrides(overrides settings.Overrides) error {
	overrides.Instances = slices.Clone(overrides.Instances)
	adapters, components := make(map[string]string), make(map[string]bool)
	for _, entry := range s.components {
		_, builtin := s.options.RuntimeAdapters[entry.Manifest.AdapterID]
		if entry.RunInProcess == nil || builtin {
			continue
		}
		components[entry.Manifest.ID] = true
		if entry.Manifest.Role == component.RoleAdapter {
			adapters[entry.Manifest.AdapterID] = entry.Manifest.ID
		}
	}

	problems := []error{overrides.ValidateInstances(s.configuration)}
	const installedConfig = "configure installed components in the data directory or management API"
	for i := range overrides.Instances {
		instance := &overrides.Instances[i]
		instance.Package = adapters[instance.Platform]
		if instance.Package == "" {
			problems = append(problems, fmt.Errorf("adapter platform %q for instance %q is not registered in code; %s", instance.Platform, instance.ID, installedConfig))
		}
	}
	for _, id := range slices.Sorted(maps.Keys(s.options.PluginConfigs)) {
		if !components[id] {
			problems = append(problems, fmt.Errorf("component %q is not registered in code; %s", id, installedConfig))
		}
	}
	if err := errors.Join(problems...); err != nil {
		return err
	}
	return s.file.ApplyOverrides(overrides)
}
