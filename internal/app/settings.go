package app

import (
	"context"

	"github.com/AlonaBot/AlonaBot/internal/core/message/summary"
	"github.com/AlonaBot/AlonaBot/internal/core/policy"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
)

// ReloadSettings 重新读取 core_config.json，更新 Core Admin、缺省实例和日志级别；命令前缀立即读取新值，
// default_locale 在之后建立的 Session 生效。与其他管理操作串行，组件保持运行。
func (c *Core) ReloadSettings(ctx context.Context) error {
	return c.assembly.runtime.Do(ctx, func(context.Context) error { return c.reloadSettings() })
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
	summary.SetContent(configuration.LogMessageContent)
	c.assembly.router.CommandsChanged()
	var admins []policy.Admin
	for _, admin := range configuration.Admins {
		admins = append(admins, policy.Admin{AdapterID: admin.AdapterID, UserID: admin.UserID})
	}
	c.assembly.policy.SetAdmins(admins)
	c.assembly.runtime.SetAdapterDefaults()
	level := configuration.LogLevel
	if c.logLevel != nil {
		level = *c.logLevel
	}
	c.output.Levels().SetGlobal(level)
}
