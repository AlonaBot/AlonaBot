package runtime

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	"github.com/AlonaBot/AlonaBot/contracts/i18n"
	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/componentresources"
	"github.com/AlonaBot/AlonaBot/internal/core/host"
	"github.com/AlonaBot/AlonaBot/internal/core/journal"
	"github.com/AlonaBot/AlonaBot/internal/core/logging"
	"github.com/AlonaBot/AlonaBot/internal/core/packages"
	"github.com/AlonaBot/AlonaBot/internal/core/process"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/supervisor"
)

// tracksRuntime 报告组件角色是否维护持久运行态。
func tracksRuntime(role component.Role) bool {
	return role == component.RolePlugin || role == component.RoleAgent
}

// recordRuntime 在 Core 运行循环串行化组件变更的基础上，与进程清理共用逐插件锁。
func (c *Runtime) recordRuntime(ctx context.Context, in component.Install, next component.RuntimeState, reason string) error {
	if !tracksRuntime(in.Role) {
		return nil
	}

	// 1. 在逐插件锁内持久化变化后的运行状态、原因和时间。
	unlock := c.store.Component.LockPlugin(in.PluginID)
	defer unlock()
	current, err := c.store.Component.RuntimeStatus(ctx, in.PluginID)
	if err != nil {
		return err
	}
	if current.State == next && current.Reason == reason {
		return nil
	}

	previous := current.State
	current.State, current.Reason, current.ChangedAt = next, reason, time.Now().UTC()
	if err := c.store.Component.SetRuntimeStatus(ctx, in.PluginID, current); err != nil {
		return err
	}

	// 2. 持久化成功后记录状态变化，仅变更原因时不重复记录状态迁移。
	if previous != next {
		log := slog.Debug
		message := fmt.Sprintf("Component %s changed from %s to %s", in.PluginID, previous, next)
		if next == component.RuntimeFailed {
			log = slog.Error
			message = fmt.Sprintf("Component %s failed (previous state %s)", in.PluginID, previous)
		}
		if reason != "" {
			description := reason
			if stopReason, ok := strings.CutPrefix(reason, "STOP_REASON_"); ok {
				description = strings.ToLower(strings.ReplaceAll(stopReason, "_", " "))
			}
			message += ": " + description
		}
		log(message, "plugin_id", in.PluginID, "previous_state", previous, "state", next, "reason", reason)
	}
	return nil
}

// RecoverRuntime 在 Journal 清理后核对旧 SDK 是否仍持有跨代次锁，再发布当前运行状态。
func (c *Runtime) RecoverRuntime(ctx context.Context, installs []component.Install, blocked []string) ([]string, error) {
	for _, in := range installs {
		if in.Uninstalled || in.Role == component.RoleWebUI && in.Entrypoint == "" {
			continue
		}

		// 1. 核对仍可尝试恢复的组件是否已归还跨代次锁，补充受阻组件。
		if !slices.Contains(blocked, in.PluginID) {
			lock, err := process.LockRuntime(filepath.Join(c.dir, "plugins", in.PluginID))
			if err == nil {
				if err := lock.Unlock(); err != nil {
					return nil, err
				}
			} else if !errors.Is(err, os.ErrNotExist) {
				blocked = append(blocked, in.PluginID)
				slog.Error(fmt.Sprintf("Failed to verify the previous process of component %s: %v", in.PluginID, err), "plugin_id", in.PluginID, "error", err)
			}
		}

		// 2. 仅为 Plugin 和 Agent 写运行状态。受阻记为 Failed。
		if slices.Contains(blocked, in.PluginID) {
			if err := c.recordRuntime(ctx, in, component.RuntimeFailed, "previous runtime could not be cleared"); err != nil {
				return nil, err
			}
			continue
		}

		if !tracksRuntime(in.Role) {
			continue
		}
		status, err := c.store.Component.RuntimeStatus(ctx, in.PluginID)
		if err != nil {
			return nil, err
		}

		// 未受阻时，仅将 Active、Waking 或 Quiescing 改为 Stopped。
		switch status.State {
		case component.RuntimeActive, component.RuntimeWaking, component.RuntimeQuiescing:
			if err := c.recordRuntime(ctx, in, component.RuntimeStopped, "core startup"); err != nil {
				return nil, err
			}
		}
	}
	return blocked, nil
}

// startInstalled 恢复当前代次或准备首装，将本次取得的资源交给运行槽。
func (c *Runtime) startInstalled(ctx context.Context, install component.Install) (running *runningComponent, err error) {
	// 1. 检查启动门禁并确定代次。
	if err := c.startGate(install.PluginID); err != nil {
		return nil, err
	}
	dir := c.dir
	defer func() {
		if err != nil && (running == nil || running.failure == nil) {
			err = errors.Join(err, c.recordRuntime(context.WithoutCancel(ctx), install, component.RuntimeFailed, err.Error()))
		}
	}()

	generation, err := c.store.Component.Active(ctx, install.PluginID)
	if err != nil {
		return nil, err
	}

	// 2. 核对包清单后才允许提供 WebUI 或读取当前代次的路由快照。
	indexed := install.UsesRouteSnapshot()
	verified := false
	if indexed {
		defer func() {
			if err == nil {
				return
			}
			var validation *validate.Error
			var phase *host.PhaseError
			if !verified || errors.As(err, &validation) && validation.Code == pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION ||
				errors.As(err, &phase) && phase.Code == pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION {
				c.router.RemoveRouteSnapshot(install.PluginID)
			}
		}()
	}

	packageDir, err := InstalledDirectory(dir, install)
	if err != nil {
		return nil, err
	}
	parsed, err := InstalledManifest(install, packageDir)
	if err != nil {
		return nil, err
	}
	staticWebUI := install.Role == component.RoleWebUI && install.Entrypoint == ""
	if err := packages.CheckWebUIVersion(parsed.Manifest); err != nil {
		if !staticWebUI {
			c.failures.Store(install.PluginID, err)
			slog.Error(fmt.Sprintf("Failed to start component %s: %v", install.PluginID, err), "plugin_id", install.PluginID, "error", err)
		}
		return nil, err
	}
	if err := packages.CheckProtocol(parsed.Manifest); err != nil {
		if generation == "" || !indexed {
			c.failures.Store(install.PluginID, err)
		}
		if !tracksRuntime(install.Role) {
			slog.Error(fmt.Sprintf("Failed to start component %s: %v", install.PluginID, err), "plugin_id", install.PluginID, "error", err)
		}
		return nil, err
	}
	if staticWebUI {
		return nil, nil
	}
	if generation == "" {
		return c.prepareCandidate(ctx, journal.Operation{Type: component.JournalFirstInstall, PluginID: install.PluginID})
	}

	var snapshot component.RouteSnapshot
	if indexed {
		snapshot, err = c.store.Component.ActiveRouteSnapshot(ctx, install.PluginID)
		if err != nil {
			return nil, fmt.Errorf("load active route snapshot: %w", err)
		}
	}

	// 3. 构造已经核对协议与快照的进程启动资源。
	pluginDir := filepath.Join(dir, "plugins", install.PluginID)
	if err := os.MkdirAll(pluginDir, 0o700); err != nil {
		return nil, err
	}
	boot := Bootstrap(generation)
	boot.DatabaseDescriptor.ActivationReason = pb.ActivationReason_ACTIVATION_REASON_RESUME
	spec, running, err := c.installedSpec(ctx, install, packageDir, parsed, boot)
	if err != nil {
		return nil, err
	}

	if indexed {
		c.router.SetRouteSnapshot(install.PluginID, snapshot.GenerationID, snapshot.Routes)
		verified = true
	}

	// 4. 启动并发布 Session，成功后再用包内 Schema 启动 Adapter 实例。
	err = c.launch(ctx, running, spec)
	if err != nil {
		return nil, err
	}
	if err := c.attach(ctx, running); err != nil {
		return running, err
	}

	var instanceSchema []byte
	if install.Role == component.RoleAdapter {
		instanceSchema, err = os.ReadFile(filepath.Join(packageDir, "adapter_config_schema.json"))
		if err != nil {
			return running, err
		}
	}
	if err := c.startInstances(ctx, running, instanceSchema); err != nil {
		return running, err
	}

	pid := running.process.Process.Pid()
	logComponentStarted(install, generation, "resume", pid)
	return running, nil
}

// installedSpec 在停机前构造完整启动输入并准备数据目录；调用方决定准备或直接启动。
// 返回的运行上下文与 Handler/Detach 共用 Caller，启动后由调用方附加 Instance。
func (c *Runtime) installedSpec(ctx context.Context, in component.Install, packageDir string, parsed *manifest.Result, boot *pb.Bootstrap) (supervisor.Spec, *runningComponent, error) {
	// 1. 使用已核对的清单，完成入口、Schema 和文案的启动前检查。
	boot.PackageDir = packageDir
	m := parsed.Manifest
	for _, warning := range parsed.Warnings {
		slog.Warn(fmt.Sprintf("Component %s has an installed manifest warning: %s", m.ID, warning), "plugin_id", m.ID, "warning", warning)
	}

	executable, err := process.Entrypoint(packageDir, in.Entrypoint)
	if err != nil {
		return supervisor.Spec{}, nil, err
	}
	resources, err := packageResources(packageDir)
	if err != nil {
		if in.UsesRouteSnapshot() {
			return supervisor.Spec{}, nil, &validate.Error{Code: pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, Message: err.Error()}
		}
		return supervisor.Spec{}, nil, err
	}
	schemas, err := optionSchemas(resources)
	if err != nil {
		return supervisor.Spec{}, nil, err
	}
	if _, problems := i18n.Parse(resources.I18n); len(problems) != 0 {
		return supervisor.Spec{}, nil, fmt.Errorf("installed message catalog: %v", problems)
	}

	// 2. 填充同代次的 Bootstrap，包括配置摘要、Profile 覆盖、数据库与数据目录。
	// Schema 摘要绑定包内声明，所有已安装组件的启动共用同一输入。
	boot.ConfigSchemaHash = nil
	if (in.UsesRouteSnapshot() || in.Role == component.RoleWebUI) && schemas.config != nil {
		boot.ConfigSchemaHash = schemas.config.Hash()
	}
	if err := c.profiles.BootstrapProfiles(ctx, in.PluginID, schemas.config, boot); err != nil {
		return supervisor.Spec{}, nil, err
	}

	boot.LogLevel = logging.ProtoLevel(c.output.Levels().Source(in.PluginID))
	setBootstrapDatabase(boot.DatabaseDescriptor, in.Role, m)
	boot.PluginDataDir, err = preparePluginDataDir(c.dir, in.PluginID)
	if err != nil {
		return supervisor.Spec{}, nil, err
	}

	// 3. 让 supervisor 与运行槽共用同一 Caller，按安装角色接入唤醒流程。
	running := &runningComponent{id: in.PluginID, install: in, caller: router.NewCaller(in.PluginID, boot.GenerationId), schemas: schemas}
	spec := supervisor.Spec{Role: in.Role, AdapterID: in.AdapterID, PluginID: in.PluginID, PluginDir: filepath.Join(c.dir, "plugins", in.PluginID),
		Executable: executable, Stdio: c.stdio, BuildDigest: in.BuildDigest, GenerationID: boot.GenerationId, Bootstrap: boot, ConfigSchema: resources.ConfigSchema, I18n: resources.I18n,
		DefaultLocale: c.settings.Settings().DefaultLocale, Handler: c.handler(running, in), ObserveRejected: c.rejectionObserver(running), Global: c.global,
		Limits: host.NewLimits(c.values), Stop: host.NewStopTiming(c.values), Log: c.output.Plugin(in.PluginID, boot.GenerationId, componentLogAttrs(in)...), Scheduler: c.scheduler, HTTP: c.http,
		MemorySoftLimit: c.values.PluginMemorySoftLimit, ExtraEnv: c.environment,
		Acquired: c.acquireProcess(running), Detach: func() { c.detach(running) }}

	if in.UsesRouteSnapshot() {
		spec.Waker = c.waker
		running.activity = true
	}
	return spec, running, nil
}

// setBootstrapDatabase 根据组件角色和安装包声明，填写本次启动的数据库后端与迁移模式。
// 保留 database 中的其他字段，供 Core 准备数据库文件、SDK 打开数据库并执行迁移。
func setBootstrapDatabase(
	database *pb.DatabaseDescriptor,
	role component.Role,
	declaration *manifest.Manifest,
) {
	// 1. 先重置为无业务数据库、无迁移，再按本次安装包声明覆盖。
	database.Backend = pb.DatabaseBackend_DATABASE_BACKEND_NONE
	database.MigrationMode = pb.MigrationMode_MIGRATION_MODE_NONE

	// 2. 映射 SDK 需要核对的迁移模式；未声明迁移时保持 NONE。
	// （即使角色不支持业务库也原样写入，供注册阶段按契约校验。）
	switch declaration.MigrationMode {
	case manifest.MigrationSelf:
		database.MigrationMode = pb.MigrationMode_MIGRATION_MODE_SELF
	case manifest.MigrationVersioned:
		database.MigrationMode = pb.MigrationMode_MIGRATION_MODE_VERSIONED
	}

	// 3. 为需要受管数据库的组件启用 SQLite。
	// managed_db 写入和声明了迁移的组件都需要数据库文件；
	// Adapter 的注册契约要求后端为 NONE，因此仅允许 Plugin、Agent 和 WebUI。
	supportsBusinessDatabase := role == component.RolePlugin ||
		role == component.RoleAgent ||
		role == component.RoleWebUI
	requiresBusinessDatabase := declaration.PrepareEffects == manifest.EffectsManagedDB ||
		database.MigrationMode != pb.MigrationMode_MIGRATION_MODE_NONE
	if supportsBusinessDatabase && requiresBusinessDatabase {
		database.Backend = pb.DatabaseBackend_DATABASE_BACKEND_SQLITE
	}
}

// InstalledDirectory 找到与当前安装摘要绑定的不可变包目录。
func InstalledDirectory(dir string, install component.Install) (string, error) {
	// MoveTo 已将版本与归档摘要前缀写入目录名；摘要绑定当前安装记录。
	digest := hex.EncodeToString(install.BuildDigest)
	if len(digest) < packages.DigestPrefixLength {
		return "", fmt.Errorf("component %s has invalid installed build digest", install.PluginID)
	}
	parent := filepath.Join(dir, "packages", install.PluginID)
	entries, err := os.ReadDir(parent)
	if err != nil {
		return "", err
	}
	var paths []string
	suffix := "-" + digest[:packages.DigestPrefixLength]
	for _, entry := range entries {
		version, matches := strings.CutSuffix(entry.Name(), suffix)
		if entry.IsDir() && matches && manifest.ValidVersion(version) {
			paths = append(paths, filepath.Join(parent, entry.Name()))
		}
	}
	if len(paths) != 1 {
		return "", fmt.Errorf("component %s: expected one installed package for build digest, found %d", install.PluginID, len(paths))
	}
	return paths[0], nil
}

// packageResources 从安装目录读取规范配置 Schema 和文案资源。
func packageResources(dir string) (componentresources.Resources, error) {
	// 1. 解析可选的组件配置与 Adapter 实例 Schema，返回规范化的资源声明。
	g := componentresources.Resources{I18n: make(map[string][]byte)}
	raw, err := os.ReadFile(filepath.Join(dir, "plugin_config_schema.json"))
	if err == nil {
		schema, problems := configschema.Parse(raw)
		if len(problems) != 0 {
			return g, fmt.Errorf("installed config schema: %v", problems)
		}
		g.ConfigSchema = schema.Canonical()
	} else if !errors.Is(err, os.ErrNotExist) {
		return g, err
	}

	raw, err = os.ReadFile(filepath.Join(dir, "adapter_config_schema.json"))
	if err == nil {
		schema, problems := configschema.Parse(raw)
		if len(problems) != 0 {
			return g, fmt.Errorf("installed adapter instance schema: %v", problems)
		}
		g.AdapterConfigSchema = schema.Canonical()
	} else if !errors.Is(err, os.ErrNotExist) {
		return g, err
	}

	// 2. 读取可选的文案目录，只把 JSON 文件加入待编译资源。
	files, err := os.ReadDir(filepath.Join(dir, "i18n"))
	if errors.Is(err, os.ErrNotExist) {
		return g, nil
	}
	if err != nil {
		return g, err
	}
	for _, file := range files {
		if file.IsDir() || !strings.HasSuffix(file.Name(), ".json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, "i18n", file.Name()))
		if err != nil {
			return g, err
		}
		g.I18n[file.Name()] = raw
	}
	return g, nil
}

// InstalledManifest 与启动共用安装身份核对，策略读取不会准备进程或业务资源。
func InstalledManifest(in component.Install, packageDir string) (*manifest.Result, error) {
	raw, err := os.ReadFile(filepath.Join(packageDir, "plugin.yaml"))
	if err != nil {
		return nil, err
	}
	parsed, err := manifest.Parse(raw)
	if err != nil {
		return nil, err
	}
	m := parsed.Manifest
	if m.ID != in.PluginID || m.Role != in.Role || m.AdapterID != in.AdapterID || m.Entrypoint != in.Entrypoint {
		return nil, fmt.Errorf("installed manifest identity differs from record for %s", in.PluginID)
	}
	if in.UsesRouteSnapshot() && (m.Source != in.Source || m.Version != in.Version) {
		return nil, &validate.Error{Code: pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, Message: fmt.Sprintf("installed manifest source or version differs for %s", in.PluginID)}
	}
	return parsed, nil
}

// componentLogAttrs 从 Core 的安装记录绑定可信来源类别，Adapter 的实例字段由 SDK 记录携带。
func componentLogAttrs(install component.Install) []slog.Attr {
	if install.Role == component.RoleAdapter {
		return []slog.Attr{slog.String(logging.KeyComponent, logging.ComponentAdapter), slog.String(logging.KeyAdapterID, install.AdapterID)}
	}
	return nil
}

// logComponentStarted 记录组件本次启动的版本、代次和进程。
func logComponentStarted(install component.Install, generation, mode string, pid int) {
	version := "v" + strings.TrimPrefix(install.Version, "v")
	slog.Info(fmt.Sprintf("Component %s started (%s, PID %d)", install.PluginID, version, pid),
		"plugin_id", install.PluginID, "version", install.Version, "generation_id", generation, "mode", mode, "pid", pid)
}
