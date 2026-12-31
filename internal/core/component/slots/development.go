package slots

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	"github.com/AlonaBot/AlonaBot/contracts/i18n"
	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/component/launch"
	"github.com/AlonaBot/AlonaBot/internal/core/config"
	"github.com/AlonaBot/AlonaBot/internal/core/host"
	"github.com/AlonaBot/AlonaBot/internal/core/logging"
	"github.com/AlonaBot/AlonaBot/internal/core/packages"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"github.com/AlonaBot/AlonaBot/internal/core/supervisor"
	"github.com/AlonaBot/AlonaBot/internal/shared/componentresources"
	"github.com/AlonaBot/AlonaBot/internal/shared/inproc"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
)

// StartDevelopment 为开发组件创建独立 Session，准备资源与配置后启动实际进程或 SDK 生命周期。
func (c *Controller) StartDevelopment(ctx context.Context, entry launch.Development) (err error) {
	if err := packages.CheckProtocol(entry.Manifest); err != nil {
		return err
	}
	dir, id := c.Registry.dir, entry.Manifest.ID
	if err := c.Registry.startGate(id); err != nil {
		return err
	}

	// 1. 代码配置替换整个文件对象，文件内容只在普通开发启动时读取。
	pluginDir := filepath.Join(dir, "plugins", id)
	codeConfig := c.Registry.pluginConfigs[id]
	configJSON := codeConfig
	if codeConfig == nil {
		configPath := filepath.Join(pluginDir, config.SnapshotFile)
		configJSON, err = os.ReadFile(configPath)
		if errors.Is(err, os.ErrNotExist) {
			configJSON = []byte(launch.EmptyConfig)
		} else if err != nil {
			return errors.Join(entry.Binding.Resources.Err, fmt.Errorf("read %s: %w", configPath, err))
		}
		if !validate.IsJSONObject(configJSON) {
			return errors.Join(entry.Binding.Resources.Err, fmt.Errorf("config %s must be a JSON object", configPath))
		}
	}

	schemas, err := optionSchemas(entry.Binding.Resources)
	if err != nil {
		return errors.Join(entry.Binding.Resources.Err, fmt.Errorf("component %s options schema: %w", id, err))
	}
	translationSchema := schemas.config
	if entry.Manifest.Role == component.RoleAdapter {
		translationSchema = schemas.adapter
	}
	var translationErrors []error
	for _, problem := range componentresources.CheckConfigTranslations(translationSchema, entry.Binding.Resources.I18n) {
		translationErrors = append(translationErrors, fmt.Errorf("%s: %s", problem.Path, problem.Message))
	}
	if err := errors.Join(translationErrors...); err != nil {
		return errors.Join(entry.Binding.Resources.Err, fmt.Errorf("component %s config translations: %w", id, err))
	}
	secretPatterns, secretPaths := launch.DevelopmentSecretPaths(schemas.config)

	generation := component.DevelopmentGenerationPrefix + id
	boot := launch.Bootstrap(generation)
	boot.CandidateConfigJson = string(configJSON)
	if entry.Manifest.Role != component.RoleAdapter {
		boot.DatabaseDescriptor, err = launch.DevelopmentDatabase(pluginDir, entry.Manifest.MigrationMode)
		if err != nil {
			return err
		}
	}

	current := c.settings.Settings()
	if _, explicit := current.LogSources[id]; !explicit {
		c.startup.Levels.SetSource(id, slog.LevelDebug)
	} else if current.LogSources[id] == "inherit" {
		c.startup.Levels.InheritSource(id)
	}
	boot.LogLevel = logging.ProtoLevel(c.startup.Levels.Source(id))

	// 2. 保留固定代次与已有安装身份，本次启动刷新版本与构建摘要。
	digest := entry.Digest
	if entry.Executable == "" {
		digest = make([]byte, launchRandomBytes)
		rand.Read(digest)
	}
	install, err := c.Registry.store.Component.GetInstall(ctx, id)
	if errors.Is(err, database.ErrNotFound) {
		install = component.Install{Role: entry.Manifest.Role, PluginID: id, AdapterID: entry.Manifest.AdapterID, Source: component.DevelopmentSource, BuildDigest: digest, Version: entry.Manifest.Version}
		err = c.Registry.store.Component.AddInstall(ctx, install)
	} else if err == nil {
		err = c.Registry.store.Component.SetDevBuild(ctx, id, entry.Manifest.Version, digest)
		install.Version = entry.Manifest.Version
	}
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			next, reason := component.RuntimeFailed, "development startup failed"
			if ctx.Err() == context.Canceled {
				next, reason = component.RuntimeStopped, "development startup canceled"
			}
			err = errors.Join(err, c.recordRuntime(context.WithoutCancel(ctx), install, next, reason))
		}
	}()

	// 3. 为本次启动准备固定代次、配置修订与数据目录。
	// 独立进程与同进程共用开发配置、数据库和固定代次。
	active, err := c.prepareDevelopmentGeneration(ctx, id, generation, pluginDir, boot, schemas.config)
	if err != nil {
		return err
	}

	// 4. 后续启动失败且已有运行槽时尝试停止。随后为受跟踪组件记录运行失败。
	defer func() {
		if running := c.Registry.current(id); err != nil && running != nil {
			running.startCanceled = ctx.Err() == context.Canceled
			err = errors.Join(err, c.Stop(id, pb.StopReason_STOP_REASON_DISABLE))
		}
	}()

	if entry.Executable != "" {
		return c.startDevelopmentProcess(ctx, entry, install, boot, schemas, pluginDir, current.DefaultLocale, active == "")
	}

	// 测试套件可直接提供工程目录。其余同进程组件即使没有资源也要清理上次的受管副本。
	if boot.PackageDir == "" {
		boot.PackageDir, err = launch.ReleaseDevelopmentAssets(boot.PluginDataDir, entry.Binding.Resources.Assets)
		if err != nil {
			entry.Binding.Resources.Err = errors.Join(entry.Binding.Resources.Err, fmt.Errorf("component %s assets: %w", id, err))
		}
	}

	// 5. 为同进程 SDK 建立监听与运行槽，收到首个连接后再握手。
	// 同进程调用经内部入口复用 SDK 的握手、激活和停止流程。
	if err := c.recordRuntime(ctx, install, component.RuntimeWaking, "starting"); err != nil {
		return err
	}
	listener, err := wire.ListenLoopback()
	if err != nil {
		return err
	}
	running := &runningComponent{id: id, install: install, caller: router.NewCaller(id, generation), listener: listener, startedAt: time.Now().UTC(), finished: make(chan struct{}), schemas: schemas}
	if harness := c.startup.Harness; harness != nil {
		running.adapterFixture = harness.AdapterFixtures[id]
	}
	c.Registry.reserve(running)
	l := &inproc.Launch{PluginID: id, Binding: entry.Binding, Secret: make([]byte, launchRandomBytes), Addr: listener.Addr().String(), BuildDigest: digest, RuntimeLockPath: filepath.Join(pluginDir, wire.RuntimeLockFile), AdapterFixture: running.adapterFixture, Log: c.startup.InProcessOutput(id, generation, componentLogAttrs(install)...)}
	rand.Read(l.Secret)
	go func() {
		running.runErr = entry.RunInProcess(l)
		_ = listener.Close() // 入口若在拨号前返回，解除 Accept 的等待。
		close(running.finished)
	}()

	stopAccept := context.AfterFunc(ctx, func() { _ = listener.Close() })
	defer stopAccept()
	if err := listener.(*net.TCPListener).SetDeadline(time.Now().Add(c.values.PhaseHello)); err != nil {
		return err
	}
	conn, err := listener.Accept()
	if err != nil {
		if ctx.Err() != nil {
			err = ctx.Err() // 监听器由上面的 AfterFunc 关闭。
		}
		return fmt.Errorf("accept %s: %w", id, err)
	}
	_ = listener.Close()
	running.conn = wire.NewStreamConn(conn)

	// 6. 握手完成后保存配置快照，再激活 Session。
	limits := host.NewLimits(c.values)
	boot.DefaultLocale = current.DefaultLocale
	messages, problems := i18n.Parse(entry.Binding.Resources.I18n)
	if len(problems) != 0 {
		return fmt.Errorf("component %s messages: %v", id, problems)
	}
	prep, err := host.Prepare(ctx, running.conn, host.Expect{Role: entry.Manifest.Role, AdapterID: entry.Manifest.AdapterID, PluginID: id, Secret: l.Secret, BuildDigest: digest,
		Offer: validate.Offer{Major: validate.ProtocolMajor, Minor: validate.ProtocolMinor}, SecretPaths: secretPatterns, ConfigSchema: schemas.config}, boot, limits)
	if err != nil {
		return err
	}

	if codeConfig == nil {
		if err := c.Registry.store.Component.SetDevGenerationConfig(ctx, generation, string(prep.ConfigSnapshot), secretPaths, prep.Corrections); err != nil {
			return err
		}
		for _, correction := range prep.Corrections {
			slog.Warn(fmt.Sprintf("Corrected configuration at %s for component %s: %s", correction.Path, id, correction.Reason), "plugin_id", id, "path", correction.Path, "reason", correction.Reason)
		}
	} else {
		c.Registry.codeConfigs.Store(id, json.RawMessage(prep.ConfigSnapshot))
	}

	activation := host.ActivateOptions{PluginID: id, GenerationID: generation, Handler: c.Bindings.handler(running, install), ObserveRejected: c.Bindings.rejectionObserver(running), Global: c.startup.Global, Limits: limits, Messages: messages}
	// 首次启动时，host.Activate 在发送 ACTIVATE 前提交 Active。
	if active == "" {
		activation.Commit = func(ctx context.Context) error {
			return c.Registry.store.Component.CommitActive(ctx, id, "", generation)
		}
	}
	return c.activateInProcessDevelopment(ctx, running, prep, activation, entry.Binding.Resources.AdapterConfigSchema)
}

// prepareDevelopmentGeneration 为固定开发代次准备 launch.Bootstrap 的包目录、配置修订、数据目录及 Profile 覆盖。
func (c *Controller) prepareDevelopmentGeneration(ctx context.Context, id, generation, pluginDir string, boot *pb.Bootstrap, schema *configschema.Schema) (string, error) {
	// 1. 先应用进程内运行环境提供的包目录和实例许可。
	if harness := c.startup.Harness; harness != nil {
		boot.PackageDir = harness.PackageDirs[id]
		if instances, restricted := harness.AllowedInstances[id]; restricted {
			if err := c.Registry.store.Component.SetAdapterInstanceAccess(ctx, id, false, instances); err != nil {
				return "", err
			}
		}
	}

	// 2. 读取本次配置修订，并在核对 Active 后登记缺失的固定开发代次。
	active, err := c.Registry.store.Component.Active(ctx, id)
	if err != nil {
		return "", err
	}
	currentConfig, err := c.Registry.store.Component.CurrentConfig(ctx, id)
	if err != nil {
		return "", err
	}
	boot.ConfigRevision = currentConfig.Revision + 1
	if active != "" && active != generation {
		return "", fmt.Errorf("dev component %s has unexpected active generation %s", id, active)
	}
	snapshots, err := c.Registry.store.Component.PluginGenerationConfigs(ctx, id)
	if err != nil {
		return "", err
	}
	if _, exists := snapshots[generation]; !exists {
		if err := c.Registry.store.Component.AddGeneration(ctx, id, generation, launch.EmptyConfig); err != nil {
			return "", err
		}
	}

	// 3. 准备数据目录和按本次 Schema 筛选的 Profile 覆盖，供 SDK 启动。
	if err := os.MkdirAll(pluginDir, 0o700); err != nil {
		return "", err
	}
	boot.PluginDataDir, err = launch.PreparePluginDataDir(c.Registry.dir, id)
	if err != nil {
		return "", err
	}
	if err := c.startup.Profiles.BootstrapProfiles(ctx, id, schema, boot); err != nil {
		return "", err
	}

	return active, nil
}

// startDevelopmentProcess 启动独立开发进程，实例启动流程返回成功后登记启用。
func (c *Controller) startDevelopmentProcess(ctx context.Context, entry launch.Development, install component.Install, boot *pb.Bootstrap, schemas componentOptionSchemas, pluginDir, defaultLocale string, firstStart bool) error {
	// 1. 用本次开发产物和迁移声明填写独立进程的启动参数。
	boot.PackageDir = entry.PackageDir
	boot.DatabaseDescriptor.MigrationMode = pb.MigrationMode_MIGRATION_MODE_NONE
	switch entry.Manifest.MigrationMode {
	case manifest.MigrationSelf:
		boot.DatabaseDescriptor.MigrationMode = pb.MigrationMode_MIGRATION_MODE_SELF
	case manifest.MigrationVersioned:
		boot.DatabaseDescriptor.MigrationMode = pb.MigrationMode_MIGRATION_MODE_VERSIONED
	}

	// 2. 启动并发布 Native Session，再按配置恢复 Adapter 实例。
	id, generation := install.PluginID, boot.GenerationId
	_, process, err := c.LaunchNative(ctx, install, supervisor.Spec{
		Role: entry.Manifest.Role, AdapterID: entry.Manifest.AdapterID, PluginID: id, PluginDir: pluginDir,
		Executable: entry.Executable, BuildDigest: entry.Digest, GenerationID: generation, Bootstrap: boot,
		ConfigSchema: entry.Binding.Resources.ConfigSchema, I18n: entry.Binding.Resources.I18n,
		Development: true, NewCandidate: firstStart, Stdio: entry.Stdio,
		DefaultLocale: defaultLocale, Global: c.startup.Global,
		Limits: host.NewLimits(c.values), Stop: host.NewStopTiming(c.values), Log: c.startup.ProcessOutput(id, generation, componentLogAttrs(install)...),
		Scheduler: c.Bindings.Scheduler, HTTP: c.Bindings.http, MemorySoftLimit: c.values.PluginMemorySoftLimit, ExtraEnv: c.startup.Environment,
	}, schemas.config, schemas.adapter)
	if err != nil {
		return err
	}
	// 普通 Adapter 单个实例启动失败时只记录错误，组件仍可启用。
	if err := c.Instances.startInstances(ctx, c.Registry.current(id), entry.Binding.Resources.AdapterConfigSchema); err != nil {
		return err
	}

	mode := "restart"
	if firstStart {
		mode = "new"
	}
	if err := c.Registry.store.Component.SetEnabled(ctx, id, true); err != nil {
		return err
	}
	logComponentStarted(install, generation, mode, process.Pid())
	return nil
}

// activateInProcessDevelopment 激活同进程 Session，发布运行槽并启动对应的 Adapter 实例。
func (c *Controller) activateInProcessDevelopment(ctx context.Context, running *runningComponent, prep *host.Prepared, activation host.ActivateOptions, adapterSchema []byte) error {
	// 1. 发布激活结果；失败时唤醒等待装配的请求并交由调用方清理。
	instance, err := host.Activate(ctx, running.conn, prep, activation)
	running.instance = instance
	c.Registry.publish(running)
	if err != nil {
		running.attachment.Complete(err)
		return err
	}
	if err := c.recordRuntime(ctx, running.install, component.RuntimeActive, "activated"); err != nil {
		running.attachment.Complete(err)
		return err
	}
	if err := c.Bindings.attach(ctx, running); err != nil {
		return err
	}

	// 2. 实例启动流程返回成功后登记启用。普通 Adapter 的单实例失败只记录错误。
	if err := c.Instances.startInstances(ctx, running, adapterSchema); err != nil {
		return err
	}
	if err := c.Registry.store.Component.SetEnabled(ctx, activation.PluginID, true); err != nil {
		return err
	}

	mode := "restart"
	if activation.Commit != nil {
		mode = "new"
	}
	logComponentStarted(running.install, activation.GenerationID, mode, os.Getpid())
	return nil
}
