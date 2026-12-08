package runtime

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
	"strings"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	"github.com/AlonaBot/AlonaBot/contracts/i18n"
	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/componentresources"
	"github.com/AlonaBot/AlonaBot/internal/core/config"
	"github.com/AlonaBot/AlonaBot/internal/core/host"
	"github.com/AlonaBot/AlonaBot/internal/core/logging"
	"github.com/AlonaBot/AlonaBot/internal/core/packages"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"github.com/AlonaBot/AlonaBot/internal/core/supervisor"
	"github.com/AlonaBot/AlonaBot/internal/inproc"
	"github.com/AlonaBot/AlonaBot/internal/wire"
)

// DevelopmentSource 让装配方在启动期解析一次开发描述并取得完整错误。
type DevelopmentSource func() (Development, error)

// Development 描述开发组件本次启动所需的构建产物或 SDK 入口。
type Development struct {
	Manifest               *manifest.Manifest
	Binding                componentresources.Binding
	Executable, PackageDir string
	Digest                 []byte
	Stdio                  bool
	RunInProcess           func(*inproc.Launch) error
}

// checkDevelopmentProtocol 核对独立开发产物的清单，同进程组件沿用握手。
func checkDevelopmentProtocol(entry Development) error {
	if entry.Executable == "" {
		return nil
	}
	return packages.CheckProtocol(entry.Manifest)
}

// StartDevelopment 为开发组件创建独立 Session，准备资源与配置后启动实际进程或 SDK 生命周期。
func (c *Runtime) StartDevelopment(ctx context.Context, entry Development) (err error) {
	if err := checkDevelopmentProtocol(entry); err != nil {
		return err
	}
	dir, id := c.dir, entry.Manifest.ID
	if err := c.startGate(id); err != nil {
		return err
	}

	// 1. 代码配置替换整个文件对象，文件内容只在普通开发启动时读取。
	pluginDir := filepath.Join(dir, "plugins", id)
	codeConfig := c.pluginConfigs[id]
	configJSON := codeConfig
	if codeConfig == nil {
		configPath := filepath.Join(pluginDir, config.SnapshotFile)
		configJSON, err = os.ReadFile(configPath)
		if errors.Is(err, os.ErrNotExist) {
			configJSON = []byte(emptyConfig)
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
	secretPatterns, secretPaths := developmentSecretPaths(schemas.config)

	generation := component.DevelopmentGenerationPrefix + id
	boot := Bootstrap(generation)
	boot.CandidateConfigJson = string(configJSON)
	if entry.Manifest.Role != component.RoleAdapter {
		boot.DatabaseDescriptor, err = developmentDatabase(pluginDir)
		if err != nil {
			return err
		}
	}

	current := c.settings.Settings()
	if _, explicit := current.LogSources[id]; !explicit {
		c.output.Levels().SetSource(id, slog.LevelDebug)
	} else if current.LogSources[id] == "inherit" {
		c.output.Levels().InheritSource(id)
	}
	boot.LogLevel = logging.ProtoLevel(c.output.Levels().Source(id))

	// 2. 保留固定代次与已有安装身份，本次启动刷新版本与构建摘要。
	digest := entry.Digest
	if entry.Executable == "" {
		digest = make([]byte, launchRandomBytes)
		rand.Read(digest)
	}
	install, err := c.store.Component.GetInstall(ctx, id)
	if errors.Is(err, database.ErrNotFound) {
		install = component.Install{Role: entry.Manifest.Role, PluginID: id, AdapterID: entry.Manifest.AdapterID, Source: component.DevelopmentSource, BuildDigest: digest, Version: entry.Manifest.Version}
		err = c.store.Component.AddInstall(ctx, install)
	} else if err == nil {
		err = c.store.Component.SetDevBuild(ctx, id, entry.Manifest.Version, digest)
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
		if running := c.current(id); err != nil && running != nil {
			running.startCanceled = ctx.Err() == context.Canceled
			err = errors.Join(err, c.Stop(id, pb.StopReason_STOP_REASON_DISABLE))
		}
	}()

	if entry.Executable != "" {
		return c.startDevelopmentProcess(ctx, entry, install, boot, schemas, pluginDir, current.DefaultLocale, active == "")
	}

	if entry.Binding.Resources.InferSchemas {
		boot.PackageDir, err = releaseDevelopmentAssets(boot.PluginDataDir, entry.Binding.Resources.Assets)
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
	if harness := inproc.HarnessFor(dir); harness != nil {
		running.adapterFixture = harness.AdapterFixtures[id]
	}
	c.reserve(running)
	l := &inproc.Launch{PluginID: id, Binding: entry.Binding, Secret: make([]byte, launchRandomBytes), Addr: listener.Addr().String(), BuildDigest: digest, RuntimeLockPath: filepath.Join(pluginDir, wire.RuntimeLockFile), AdapterFixture: running.adapterFixture, Log: c.output.Component(id, generation, componentLogAttrs(install)...)}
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
		if err := c.store.Component.SetDevGenerationConfig(ctx, generation, string(prep.ConfigSnapshot), secretPaths, prep.Corrections); err != nil {
			return err
		}
		for _, correction := range prep.Corrections {
			slog.Warn(fmt.Sprintf("Corrected configuration at %s for component %s: %s", correction.Path, id, correction.Reason), "plugin_id", id, "path", correction.Path, "reason", correction.Reason)
		}
	} else {
		c.codeSnapshots.Store(id, json.RawMessage(prep.ConfigSnapshot))
	}

	activation := host.ActivateOptions{PluginID: id, GenerationID: generation, Handler: c.handler(running, install), ObserveRejected: c.rejectionObserver(running), Global: c.global, Limits: limits, Messages: messages}
	// 首次启动时，host.Activate 在发送 ACTIVATE 前提交 Active。
	if active == "" {
		activation.Commit = func(ctx context.Context) error { return c.store.Component.CommitActive(ctx, id, "", generation) }
	}
	return c.activateInProcessDevelopment(ctx, running, prep, activation, entry.Binding.Resources.AdapterConfigSchema)
}

// prepareDevelopmentGeneration 为固定开发代次准备 Bootstrap 的包目录、配置修订、数据目录及 Profile 覆盖。
func (c *Runtime) prepareDevelopmentGeneration(ctx context.Context, id, generation, pluginDir string, boot *pb.Bootstrap, schema *configschema.Schema) (string, error) {
	// 1. 先应用进程内运行环境提供的包目录和实例许可。
	if harness := inproc.HarnessFor(c.dir); harness != nil {
		boot.PackageDir = harness.PackageDirs[id]
		if instances, restricted := harness.AllowedInstances[id]; restricted {
			if err := c.store.Component.SetAdapterInstanceAccess(ctx, id, false, instances); err != nil {
				return "", err
			}
		}
	}

	// 2. 读取本次配置修订，并在核对 Active 后登记缺失的固定开发代次。
	active, err := c.store.Component.Active(ctx, id)
	if err != nil {
		return "", err
	}
	currentConfig, err := c.store.Component.CurrentConfig(ctx, id)
	if err != nil {
		return "", err
	}
	boot.ConfigRevision = currentConfig.Revision + 1
	if active != "" && active != generation {
		return "", fmt.Errorf("dev component %s has unexpected active generation %s", id, active)
	}
	snapshots, err := c.store.Component.PluginGenerationConfigs(ctx, id)
	if err != nil {
		return "", err
	}
	if _, exists := snapshots[generation]; !exists {
		if err := c.store.Component.AddGeneration(ctx, id, generation, emptyConfig); err != nil {
			return "", err
		}
	}

	// 3. 准备数据目录和按本次 Schema 筛选的 Profile 覆盖，供 SDK 启动。
	if err := os.MkdirAll(pluginDir, 0o700); err != nil {
		return "", err
	}
	boot.PluginDataDir, err = preparePluginDataDir(c.dir, id)
	if err != nil {
		return "", err
	}
	if err := c.bootstrapProfiles(ctx, id, schema, boot); err != nil {
		return "", err
	}

	return active, nil
}

// startDevelopmentProcess 启动独立开发进程，实例启动流程返回成功后登记启用。
func (c *Runtime) startDevelopmentProcess(ctx context.Context, entry Development, install component.Install, boot *pb.Bootstrap, schemas componentOptionSchemas, pluginDir, defaultLocale string, firstStart bool) error {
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
		DefaultLocale: defaultLocale, Global: c.global,
		Limits: host.NewLimits(c.values), Stop: host.NewStopTiming(c.values), Log: c.output.Plugin(id, generation, componentLogAttrs(install)...),
		Scheduler: c.scheduler, HTTP: c.http, MemorySoftLimit: c.values.PluginMemorySoftLimit, ExtraEnv: c.environment,
	}, schemas.config, schemas.adapter)
	if err != nil {
		return err
	}
	// 普通 Adapter 单个实例启动失败时只记录错误，组件仍可启用。
	if err := c.startInstances(ctx, c.current(id), entry.Binding.Resources.AdapterConfigSchema); err != nil {
		return err
	}

	mode := "restart"
	if firstStart {
		mode = "new"
	}
	if err := c.store.Component.SetEnabled(ctx, id, true); err != nil {
		return err
	}
	logComponentStarted(install, generation, mode, process.Pid())
	return nil
}

// activateInProcessDevelopment 激活同进程 Session，发布运行槽并启动对应的 Adapter 实例。
func (c *Runtime) activateInProcessDevelopment(ctx context.Context, running *runningComponent, prep *host.Prepared, activation host.ActivateOptions, adapterSchema []byte) error {
	// 1. 发布激活结果；失败时唤醒等待装配的请求并交由调用方清理。
	instance, err := host.Activate(ctx, running.conn, prep, activation)
	running.instance = instance
	c.publish(running)
	if err != nil {
		running.completeAttachment(err)
		return err
	}
	if err := c.recordRuntime(ctx, running.install, component.RuntimeActive, "activated"); err != nil {
		running.completeAttachment(err)
		return err
	}
	if err := c.attach(ctx, running); err != nil {
		return err
	}

	// 2. 实例启动流程返回成功后登记启用。普通 Adapter 的单实例失败只记录错误。
	if err := c.startInstances(ctx, running, adapterSchema); err != nil {
		return err
	}
	if err := c.store.Component.SetEnabled(ctx, activation.PluginID, true); err != nil {
		return err
	}

	mode := "restart"
	if activation.Commit != nil {
		mode = "new"
	}
	logComponentStarted(running.install, activation.GenerationID, mode, os.Getpid())
	return nil
}

// developmentSecretPaths 读取开发配置的秘密字段路径，保留切片形式供握手、点分隔形式供状态库。
func developmentSecretPaths(schema *configschema.Schema) ([][]string, []string) {
	if schema == nil {
		return nil, nil
	}
	patterns := schema.SecretPaths()
	paths := make([]string, 0, len(patterns))
	for _, path := range patterns {
		paths = append(paths, strings.Join(path, "."))
	}
	return patterns, paths
}

// developmentDatabase 以开发库是否已存在决定启动原因为首装或恢复。
func developmentDatabase(pluginDir string) (*pb.DatabaseDescriptor, error) {
	const databaseFile = "dev.sqlite"

	path := filepath.Join(pluginDir, databaseFile)
	reason := pb.ActivationReason_ACTIVATION_REASON_RESUME
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		reason = pb.ActivationReason_ACTIVATION_REASON_FIRST_INSTALL
	} else if err != nil {
		return nil, fmt.Errorf("stat %s: %w", path, err)
	}
	return &pb.DatabaseDescriptor{Backend: pb.DatabaseBackend_DATABASE_BACKEND_SQLITE,
		SqlitePath: path, ActivationReason: reason, MigrationMode: pb.MigrationMode_MIGRATION_MODE_UNSPECIFIED}, nil
}

// StartupCleanupError 从启动错误链中移除取消，保留真实的启动与资源清理失败。
func StartupCleanupError(err error) error {
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		var remaining []error
		for _, cause := range joined.Unwrap() {
			remaining = append(remaining, StartupCleanupError(cause))
		}
		return errors.Join(remaining...)
	}
	// 单一包装链里也可能包含合并错误；有其他失败时保留整个包装及原始说明。
	for cause := errors.Unwrap(err); cause != nil; cause = errors.Unwrap(cause) {
		if _, ok := cause.(interface{ Unwrap() []error }); ok && StartupCleanupError(cause) != nil {
			return err
		}
	}
	if errors.Is(err, context.Canceled) || database.Interrupted(err) {
		return nil
	}
	var failure *validate.Error
	if errors.As(err, &failure) && failure.Code == pb.ErrorCode_ERROR_CODE_CANCELLED {
		return nil
	}
	var phase *host.PhaseError
	if errors.As(err, &phase) && phase.Code == pb.ErrorCode_ERROR_CODE_CANCELLED {
		return nil
	}
	return err
}

// Bootstrap 提供普通组件启动所需的空配置与数据库描述。
func Bootstrap(generation string) *pb.Bootstrap {
	return &pb.Bootstrap{ProfileOverridesJson: "{}", GenerationId: generation, CandidateConfigJson: emptyConfig, DefaultLocale: defaultLocale,
		DatabaseDescriptor: &pb.DatabaseDescriptor{Backend: pb.DatabaseBackend_DATABASE_BACKEND_NONE, MigrationMode: pb.MigrationMode_MIGRATION_MODE_NONE}, LogLevel: pb.LogLevel_LOG_LEVEL_INFO}
}
