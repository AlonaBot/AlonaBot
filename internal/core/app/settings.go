package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/core/auth"
	"github.com/AlonaBot/AlonaBot/internal/core/logging"
	"github.com/AlonaBot/AlonaBot/internal/core/policy"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/tracing"
	"github.com/AlonaBot/AlonaBot/internal/shared/inproc"
)

// bootstrapCore 在读取设置和状态库之前绑定启动输出，嵌入时沿用宿主的 Handler。
func (s *startup) bootstrapCore() error {
	o := s.options
	bootstrap := settings.Defaults()
	s.stderrLevel = o.DefaultStderrLevel
	if !o.Embedded && o.LogLevel != nil {
		bootstrap.LogLevel = *o.LogLevel
		s.stderrLevel = nil
	}
	if !o.Embedded && o.LogFormat != nil {
		bootstrap.LogFormat = *o.LogFormat
	}
	options := logging.Options{
		Format: logging.Format(bootstrap.LogFormat), Level: bootstrap.LogLevel, StderrLevel: s.stderrLevel,
		Stderr: os.Stderr, ConsoleOutput: o.ConsoleOutput, BufferRecords: s.values.LogBufferRecords,
	}
	if o.Embedded {
		options.Host = slog.Default().Handler()
	}
	output, err := logging.Open(options)
	if err != nil {
		return startupUsage(err)
	}
	if !o.Embedded {
		slog.SetDefault(output.DefaultLogger())
	}

	s.core = &Core{
		output: output, values: s.values, dir: s.dir, logLevel: o.LogLevel, stderrLevel: s.stderrLevel,
		done: make(chan struct{}), stopping: make(chan struct{}), startedAt: time.Now().UTC(),
		initialEnviron: s.initialEnviron, executablePath: s.executablePath, stdio: o.Stdio,
		restartSupported: o.RestartSupported, lifecycleSignal: make(chan struct{}, 1), embedded: o.Embedded,
	}
	return nil
}

// validateStartupSources 冻结本次启动的设置和安装快照，并核对监听覆盖与开发组件身份。
func (s *startup) validateStartupSources(readOnly bool) error {
	// 1. 在检查组件来源前确定本次生效的监听条件。
	file, err := settings.Load(s.dir, readOnly || s.options.Embedded)
	if err != nil {
		return startupUsage(errors.Join(s.options.Validation, s.options.Settings.ValidateInstances(settings.Settings{}), err))
	}
	s.file = file
	s.configuration = file.Settings()

	// 2. 读取代码登记，再核对当前阶段可用的组件身份。
	o := s.options
	var componentsErr error
	if readOnly || !o.ValidateBeforeOpen {
		s.core.releaseOwners, err = inproc.ClaimComponents(o.Owners)
		if err != nil {
			return startupUsage(errors.Join(o.Validation, o.Settings.ValidateInstances(s.configuration), err))
		}
		componentsErr = s.loadDevelopmentComponents()
	}
	settingsErr := s.applyOverrides(o.Settings)

	// 3. 监听安全条件基于代码覆盖后的 Base URL。
	s.configuration = s.file.Settings()
	if o.LogLevel != nil {
		s.configuration.LogLevel = *o.LogLevel
	}
	if o.LogFormat != nil {
		s.configuration.LogFormat = *o.LogFormat
	}
	if err := errors.Join(o.Validation, componentsErr, validateComponents(s.components, s.installs), settingsErr, s.validateStartupListen()); err != nil {
		return startupUsage(err)
	}
	return nil
}

// applyStartupSettings 安装实际日志，准备管理认证并应用代理环境及调优。
func (s *startup) applyStartupSettings(ctx context.Context) error {
	// 1. 先安装配置指定的 logger，认证和环境错误走实际日志入口。
	if err := s.configureStartupLogging(); err != nil {
		return err
	}
	if s.core.temporary {
		slog.Warn("Core is using a temporary data directory", "dir", s.dir)
	}

	// 2. 确保认证可用后才公布管理入口地址。
	if !s.options.Embedded || s.options.Listen != nil {
		if err := s.prepareStartupAuthentication(ctx); err != nil {
			return err
		}
		if s.options.Settings.BaseURL == "" {
			slog.Info("Manage Core at "+s.configuration.BaseURL, "url", s.configuration.BaseURL)
		}
	}

	// 3. 应用代理与运行时调优，后续组件继承本次环境。
	return s.applyStartupEnvironment()
}

// configureStartupLogging 安装配置指定的 logger，设置来源级别并打开启用的文件输出。
func (s *startup) configureStartupLogging() error {
	o, c, configuration := s.options, s.core, s.configuration

	// 1. 从启动日志切到运行日志，后续失败由 Core 清理已安装的输出。
	options := logging.Options{
		Format: logging.Format(configuration.LogFormat), Level: configuration.LogLevel, StderrLevel: s.stderrLevel,
		Stderr: os.Stderr, ConsoleOutput: o.ConsoleOutput, BufferRecords: s.values.LogBufferRecords,
	}
	if o.Embedded {
		options.Host = slog.Default().Handler()
	}
	output, err := logging.Open(options)
	if err != nil {
		return startupUsage(err)
	}
	c.output = output
	if !o.Embedded {
		slog.SetDefault(output.DefaultLogger())
	}

	// 2. 应用来源级别，再记录开发 WebUI 提示并启用配置要求的文件输出。
	for id, value := range configuration.LogSources {
		if value == "inherit" {
			continue
		}
		level := logging.LevelOff
		if value == "critical" {
			level = logging.LevelCritical
		} else if value != "off" {
			if err := level.UnmarshalText([]byte(value)); err != nil {
				return err
			}
		}
		output.Levels().SetSource(id, level)
	}
	if s.webUI != nil {
		slog.Warn("development WebUI has no manifest; Admin API version compatibility is not checked")
	}
	c.traceEnabled = configuration.LogFile.Enabled && !o.Embedded
	if c.traceEnabled {
		options := logging.FileOptions{
			Dir: filepath.Join(s.dir, "logs"), MaxSize: configuration.LogFile.MaxSize,
			MaxTotal: configuration.LogFile.MaxTotal, MaxAgeDays: configuration.LogFile.MaxAgeDays,
		}
		file := s.file
		trace, err := tracing.Open(options, func() tracing.Retention { return tracing.Retention(file.ExecutionRetention()) }, output.ReportTraceError)
		if err != nil {
			output.ReportTraceError(err)
		} else {
			c.trace = trace
			options.Notify, options.Lost = trace.Wake, trace.LogFailure
		}
		if err := output.EnableFile(options); err != nil {
			return err
		}
	}
	return nil
}

// prepareStartupAuthentication 准备首次登录凭证，并把现有凭证交给已登记的同进程套件。
func (s *startup) prepareStartupAuthentication(ctx context.Context) error {
	if err := auth.FirstToken(ctx, s.core.store.Admin, s.dir); err != nil {
		return err
	}

	if harness := s.options.Harness; harness != nil {
		token, err := os.ReadFile(filepath.Join(s.dir, auth.FirstTokenFile))
		if err != nil {
			return err
		}
		harness.DebugToken = strings.TrimSpace(string(token))
	}
	return nil
}

// settingsWithPublisher 在启动阶段直接发布设置，管理入口就绪后改由组件队列串行发布并刷新命令。
func (c *Core) settingsWithPublisher(ctx context.Context, writesReady <-chan struct{}) *settings.File {
	return c.assembly.settings.WithPublisher(func(change func() error) error {
		publish := func() error {
			err := change()
			c.assembly.router.CommandsChanged()
			return err
		}
		select {
		case <-writesReady:
			return c.assembly.slots.Queue.Do(ctx, func(context.Context) error { return publish() })
		default:
			return publish() // 启动阶段尚无并发管理写入，也没有休眠实例。
		}
	})
}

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
