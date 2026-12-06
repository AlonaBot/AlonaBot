// Package journal 编排候选的准备、原子提交、激活与失败恢复。
//
// Prepare 先完成静态检查，再持久化 started，停止旧写入者后依次登记数据库、
// 代次与 PREPARED Session。Result 持有候选，调用方须继续提交或调用 Abort。
// Abort 确认两棵进程树退出后才清理引用，按原运行状态决定是否恢复旧版；失败保留 Journal。
// Commit 在事务外复核持久资源，事务内切换 Active 与 COMMITTED，再激活同一 Session；
// 返回的 Running 由调用方装配或保留 Degraded 诊断，提交后失败保持新代次权威。
// 同包操作由编排器串行化，config 与 supervisor 仍各自取得 Store 的插件锁，
// 避免持同一锁等待自身。
package journal

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/candidate"
	"github.com/AlonaBot/AlonaBot/internal/core/config"
	"github.com/AlonaBot/AlonaBot/internal/core/packages"
	"github.com/AlonaBot/AlonaBot/internal/core/secret"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/core/supervisor"
	"github.com/AlonaBot/AlonaBot/internal/oslock"
	"github.com/AlonaBot/AlonaBot/internal/wire"
)

// Kind 指定候选的配置与数据库来源。
type Kind string

const (
	// KindFirstInstall 准备第一个代次，由 SDK 创建首库。
	KindFirstInstall Kind = "first_install"
	// KindReload 导入编辑快照，并复制当前数据库。
	KindReload Kind = "reload"
	// KindUpdate 使用预检后的新包及有效 Pending 或 Active 快照；静态 WebUI 转进程时准备首个代次。
	KindUpdate Kind = "update"
	// KindRollback 从保留代次的程序、配置与数据库准备新代次。
	KindRollback Kind = "rollback"
)

const (
	phaseStarted        = "started"
	phaseStoppedOld     = "stopped_old"
	phaseCandidateReady = "candidate_ready"
	phasePrepared       = "prepared"
	phaseFailed         = "failed"
	phaseCleaned        = "cleaned"
	phaseCommitted      = "committed"
	emptyConfig         = "{}"
	packageDigestPrefix = 12 // 与 packages.Staged.MoveTo 的目录命名一致。
)

// Options 绑定同一 Core 的状态、配置和运行循环入口。
// Stop/Resume 直接在操作所有者内执行，回调不再排入 Core 的操作队列。
type Options struct {
	Store    *state.Store
	Secrets  *secret.Store
	Config   *config.Service
	Settings *settings.File
	DataDir  string
	State    func(id string) string
	Spec     func(ctx context.Context, in state.Install, packageDir string, boot *pb.Bootstrap) (supervisor.Spec, error)
	Stop     func(ctx context.Context, id string, reason pb.StopReason) error
	Resume   func(ctx context.Context, id string) error
	Blocked  func(id string) bool // 仍由当前 Core 持有未交回的进程资源。
}

// Orchestrator 持有候选准备所需入口与逐包操作互斥。
type Orchestrator struct {
	opt   Options
	locks sync.Map // 值为 *sync.Mutex；不与 Store.LockPlugin 嵌套。
}

// Result 交接同一候选代次和 PREPARED Session，内部保存清理与恢复所有权。
type Result struct {
	OpID, Generation string
	Prepared         *candidate.Prepared // NONE 后端为 nil。
	Session          *supervisor.Prepared
	record           state.Journal
	pluginDir        string
	stopAttempted    bool
	oldStopped       bool
	resumed          bool
	generationOwned  bool
	databaseOwned    bool
	cause            error  // Abort 重入保留首次失败。
	snapshotInput    []byte // 本次首装或重载实际应用的编辑快照，供提交后核对。
}

// KeepRunning 决定提交后是否保留候选 Session。更新按原启用意图启动新代次，即使旧 Session 已丢失。
func (r *Result) KeepRunning() bool {
	return r.record.Kind == string(KindFirstInstall) || r.record.WasEnabled &&
		(r.record.Kind == string(KindUpdate) || r.record.WasRunning || r.record.ExpectedOld == "")
}

// New 返回绑定 opt 的候选编排器。
func New(opt Options) *Orchestrator { return &Orchestrator{opt: opt} }

func (o *Orchestrator) lock(id string) func() {
	value, _ := o.locks.LoadOrStore(id, &sync.Mutex{})
	mu := value.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

func precondition(message string) error {
	return &validate.Error{Code: pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, Message: message}
}

// Prepare 完成静态检查、停止旧写入者和候选准备，停在 PREPARED。
// manualMigrationApproved 确认已停用并备份 external 数据，仅传给本次 Session。
// 写 Journal 之后发生的错误连同 Result 返回，由调用方 Abort。
// snapshotInput 是本次重载实际导入的磁盘内容；应用既有 Pending 时传 nil。
func (o *Orchestrator) Prepare(ctx context.Context, pluginID string, kind Kind, staged *packages.Staged, manualMigrationApproved bool, snapshotInput []byte) (*Result, error) {
	return o.prepare(ctx, pluginID, kind, staged, "", manualMigrationApproved, snapshotInput)
}

func (o *Orchestrator) prepare(ctx context.Context, pluginID string, kind Kind, staged *packages.Staged, source string, manualMigrationApproved bool, snapshotInput []byte) (*Result, error) {
	unlock := o.lock(pluginID)
	defer unlock()

	// 1. 静态检查全部在 Journal 与停机之前，旧配置交给 SDK 迁移。
	if (kind != KindFirstInstall && kind != KindReload && kind != KindUpdate && kind != KindRollback) || (kind == KindUpdate) != (staged != nil) {
		return nil, precondition("candidate kind and staged package do not match")
	}
	in, err := o.opt.Store.GetInstall(ctx, pluginID)
	if err != nil {
		return nil, err
	}
	active, err := o.opt.Store.Active(ctx, pluginID)
	if err != nil {
		return nil, err
	}
	firstWebUIProcess := kind == KindUpdate && in.Role == state.RoleWebUI && in.Entrypoint == "" && active == "" && staged.Manifest.Entrypoint != ""
	if in.Uninstalled || in.Role == state.RoleWebUI && in.Entrypoint == "" && !firstWebUIProcess || in.Source == "dev" || strings.HasPrefix(active, "dev:") {
		return nil, precondition("component does not support candidate preparation")
	}
	if kind != KindFirstInstall && active == "" && !firstWebUIProcess {
		return nil, precondition("candidate preparation requires an active generation")
	}
	if kind == KindFirstInstall && active != "" {
		return nil, precondition("first install already has an active generation")
	}
	resourceKind := kind
	if firstWebUIProcess {
		// 程序身份仍按 UPDATE 原子切换，配置和数据库按首装准备。
		resourceKind = KindFirstInstall
	}
	records, err := o.opt.Store.Journals(ctx, pluginID)
	if err != nil {
		return nil, err
	}
	for _, record := range records {
		if record.Phase != phaseCleaned && record.Phase != phaseCommitted {
			return nil, precondition("component has an unfinished candidate operation: " + record.OpID)
		}
	}
	wasEnabled, err := o.opt.Store.Enabled(ctx, pluginID)
	if err != nil {
		return nil, err
	}
	packageDir, err := o.installedPackage(in)
	if err != nil {
		return nil, err
	}
	oldManifest, err := readManifest(packageDir)
	if err != nil {
		return nil, err
	}
	target := in
	m := oldManifest
	if staged != nil {
		packageDir = staged.Dir
		m = staged.Manifest
		target.Entrypoint, target.Version, target.PublisherKeyID = m.Entrypoint, m.Version, ""
		target.BuildDigest = staged.Digest
	}
	if kind == KindRollback {
		record, err := o.rollbackSource(ctx, pluginID, source, active, records)
		if err != nil {
			return nil, err
		}
		target.Entrypoint, target.Version = record.Entrypoint, record.Version
		target.BuildDigest, target.PublisherKeyID = record.BuildDigest, record.PublisherKeyID
		packageDir, err = o.installedPackage(target)
		if err != nil {
			return nil, err
		}
		m, err = readManifest(packageDir)
		if err != nil {
			return nil, err
		}
	} else {
		source = active
	}
	external := oldManifest.PrepareEffects == manifest.EffectsExternal || m.PrepareEffects == manifest.EffectsExternal
	if manualMigrationApproved {
		// 运行循环内复核停用意图；许可只交给本次候选，不进入持久恢复状态。
		if !external || active == "" || wasEnabled || o.opt.State(pluginID) != "" {
			return nil, precondition("manual migration requires a disabled external component with an active generation and no running session")
		}
	} else if kind != KindFirstInstall && external {
		return nil, precondition("NEEDS_MANUAL_MIGRATION: disable the component, back up external data, then explicitly approve this candidate")
	}
	if in.Role == state.RoleAdapter {
		if err := o.trialInstances(in, packageDir); err != nil {
			return nil, err
		}
	}
	configuration, err := o.configuration(ctx, pluginID, source, resourceKind)
	if err != nil {
		return nil, err
	}
	boot := &pb.Bootstrap{ProfileOverridesJson: "{}", GenerationId: "gen-" + rand.Text(), CandidateConfigJson: string(configuration),
		DatabaseDescriptor: &pb.DatabaseDescriptor{ActivationReason: activationReason(resourceKind), ManualMigrationApproved: manualMigrationApproved}}
	spec, err := o.opt.Spec(ctx, target, packageDir, boot)
	if err != nil {
		return nil, err
	}
	spec.NewCandidate, spec.ExpectedOld = true, active
	spec.Secrets = o.opt.Secrets
	if kind == KindRollback {
		// 来源快照中仍有历史 secret 路径，回退后继续加密保存未知字段。
		spec.KeptSecretPaths, err = o.opt.Store.GenerationSecretPaths(ctx, source)
		if err != nil {
			return nil, err
		}
	}
	pluginDir, err := filepath.Abs(spec.PluginDir)
	if err != nil {
		return nil, err
	}

	// 2. 记录操作身份，再取得新包的清理所有权；安装记录始终保持旧程序身份。
	r := &Result{OpID: "op-" + rand.Text(), Generation: boot.GenerationId, pluginDir: pluginDir, snapshotInput: snapshotInput}
	if resourceKind == KindFirstInstall {
		r.snapshotInput = configuration
	}
	if len(r.snapshotInput) == 0 && active != "" {
		previous, err := o.opt.Store.EffectiveGenerationConfig(ctx, active)
		if err != nil {
			return nil, err
		}
		r.snapshotInput = []byte(previous)
	}
	r.record = state.Journal{OpID: r.OpID, PluginID: pluginID, Kind: string(kind), ExpectedOld: active, NewGeneration: r.Generation, Phase: phaseStarted,
		PackageDir: packageDir, Entrypoint: target.Entrypoint, Version: target.Version, PublisherKeyID: target.PublisherKeyID, BuildDigest: target.BuildDigest,
		WasRunning: o.opt.State(pluginID) != "", WasEnabled: wasEnabled}
	if err := o.opt.Store.CreateJournal(ctx, r.record); err != nil {
		return nil, err
	}
	if staged != nil {
		relative, err := filepath.Rel(packageDir, spec.Executable)
		if err != nil {
			return r, err
		}
		final, err := staged.MoveTo(filepath.Join(o.opt.DataDir, "packages"))
		if err != nil {
			return r, err
		}
		r.record.PackageDir, r.record.OwnsPackage = final, true
		spec.Executable = filepath.Join(final, relative)
		// 即使请求已取消，取得的程序引用仍须登记，供 Abort 或崩溃恢复处理。
		syncErr := persistPackage(final)
		if err := errors.Join(syncErr, o.save(context.WithoutCancel(ctx), r, phaseStarted)); err != nil {
			return r, err
		}
	}

	// 3. 运行槽确认旧写入者退出并归还资源后，再核对跨代次系统锁。
	r.stopAttempted = true
	if err := o.opt.Stop(ctx, pluginID, stopReason(kind)); err != nil {
		return r, err
	}
	r.oldStopped = true
	if err := os.MkdirAll(pluginDir, 0o700); err != nil {
		return r, err
	}
	if err := checkRuntime(pluginDir); err != nil {
		return r, err
	}
	if err := o.save(ctx, r, phaseStoppedOld); err != nil {
		return r, err
	}

	// 4. 数据库独立准备后登记代次。初始快照使用空对象，避免明文落入状态库。
	database := spec.Bootstrap.GetDatabaseDescriptor()
	if database.GetBackend() == pb.DatabaseBackend_DATABASE_BACKEND_SQLITE {
		copyReason := activationReason(resourceKind)
		if kind == KindRollback {
			// 数据库层复用 UPDATE 的 Backup API 分支，Session 仍声明 ROLLBACK。
			copyReason = pb.ActivationReason_ACTIVATION_REASON_UPDATE
		}
		r.Prepared, err = candidate.PrepareDatabase(ctx, candidate.Request{PluginID: pluginID, PluginDir: pluginDir, Reason: copyReason, FromGeneration: source, NewGeneration: r.Generation})
		if err != nil {
			// PrepareDatabase 清理失败时，仍登记本操作独占代次目录中的残留资源。
			path := filepath.Join(pluginDir, "generations", r.Generation, "db.sqlite")
			if _, statErr := os.Stat(filepath.Dir(path)); statErr == nil {
				r.record.DatabasePath = path
				r.databaseOwned = true
				err = errors.Join(err, o.save(context.WithoutCancel(ctx), r, phaseStoppedOld))
			} else if !errors.Is(statErr, os.ErrNotExist) {
				err = errors.Join(err, statErr)
			}
			return r, err
		}
		r.databaseOwned = true
		r.record.DatabasePath = r.Prepared.DatabasePath
		database.SqlitePath = r.Prepared.DatabasePath
		if resourceKind == KindFirstInstall {
			// SDK 可以延迟打开首库；预先发布空 SQLite 文件，使提交前引用已持久化。
			file, err := os.OpenFile(database.SqlitePath, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
			if err != nil {
				return r, err
			}
			if err := file.Close(); err != nil {
				return r, err
			}
		}
		if err := o.save(context.WithoutCancel(ctx), r, phaseStoppedOld); err != nil {
			return r, err
		}
	}
	if err := o.opt.Store.AddGeneration(ctx, pluginID, r.Generation, emptyConfig); err != nil {
		return r, err
	}
	r.generationOwned = true
	// Pending、旧代次与其他候选的快照持续保护已有 secret 引用。
	if err := o.save(ctx, r, phaseCandidateReady); err != nil {
		return r, err
	}

	// 5. supervisor 只运行到 PREPARED；候选不进入普通异常恢复或业务装配。
	if !r.KeepRunning() {
		// 停用意图跨提交保留，候选激活仅完成生命周期，不发布 HTTP 或调度。
		spec.HTTP, spec.Scheduler, spec.CommandsChanged = nil, nil, nil
	}
	r.Session, err = supervisor.Prepare(ctx, o.opt.Store, spec)
	if err != nil {
		return r, err
	}
	r.record.SessionID = append([]byte(nil), r.Session.Registration.SessionID...)
	if r.Prepared != nil {
		if err := persistDatabase(r.Prepared.DatabasePath, resourceKind == KindFirstInstall); err != nil {
			return r, err
		}
	}
	if err := o.save(ctx, r, phasePrepared); err != nil {
		return r, err
	}
	return r, nil
}

func (o *Orchestrator) save(ctx context.Context, r *Result, phase string) error {
	next := r.record
	next.Phase = phase
	if err := o.opt.Store.UpdateJournal(ctx, next); err != nil {
		return err
	}
	r.record = next
	return nil
}

func activationReason(kind Kind) pb.ActivationReason {
	switch kind {
	case KindFirstInstall:
		return pb.ActivationReason_ACTIVATION_REASON_FIRST_INSTALL
	case KindReload:
		return pb.ActivationReason_ACTIVATION_REASON_RELOAD
	case KindRollback:
		return pb.ActivationReason_ACTIVATION_REASON_ROLLBACK
	default:
		return pb.ActivationReason_ACTIVATION_REASON_UPDATE
	}
}

func stopReason(kind Kind) pb.StopReason {
	if kind == KindUpdate || kind == KindRollback {
		return pb.StopReason_STOP_REASON_UPDATE
	}
	return pb.StopReason_STOP_REASON_RELOAD
}

func (o *Orchestrator) installedPackage(in state.Install) (string, error) {
	dir, err := filepath.Abs(o.opt.DataDir)
	if err != nil {
		return "", err
	}
	digest := hex.EncodeToString(in.BuildDigest)
	if len(digest) < packageDigestPrefix {
		return "", precondition("installed build digest is invalid")
	}
	return filepath.Join(dir, "packages", in.PluginID, in.Version+"-"+digest[:packageDigestPrefix]), nil
}

func readManifest(dir string) (*manifest.Manifest, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "plugin.yaml"))
	if err != nil {
		return nil, err
	}
	parsed, err := manifest.Parse(raw)
	if err != nil {
		return nil, err
	}
	return parsed.Manifest, nil
}

func (o *Orchestrator) trialInstances(in state.Install, dir string) error {
	raw, err := os.ReadFile(filepath.Join(dir, "adapter_config_schema.json"))
	if err != nil {
		return err
	}
	schema, problems := configschema.Parse(raw)
	if len(problems) != 0 {
		return precondition(fmt.Sprintf("adapter instance schema: %v", problems))
	}
	group := o.opt.Settings.Settings().Adapters[in.AdapterID]
	if group.Package != "" && group.Package != in.PluginID {
		return nil
	}
	var diagnostics []string
	for _, problem := range o.opt.Settings.TrialInstances(in.AdapterID, schema) {
		diagnostics = append(diagnostics, fmt.Sprintf("instance %s at %s: %s", problem.InstanceID, problem.Path, problem.Reason))
	}
	if len(diagnostics) != 0 {
		return precondition(strings.Join(diagnostics, "; "))
	}
	return nil
}

func (o *Orchestrator) configuration(ctx context.Context, id, active string, kind Kind) ([]byte, error) {
	if kind == KindRollback {
		snapshot, err := o.opt.Store.GenerationConfig(ctx, active)
		if err != nil {
			return nil, err
		}
		return config.Canonical([]byte(snapshot))
	}
	if kind == KindReload || kind == KindUpdate {
		pending, found, err := o.opt.Config.Pending(ctx, id)
		if err != nil {
			return nil, err
		}
		if found {
			return pending.ConfigJSON, nil
		}
		if kind == KindReload {
			pending, err := o.opt.Config.ImportSnapshot(ctx, id)
			return pending.ConfigJSON, err
		}
		snapshot, err := o.opt.Store.EffectiveGenerationConfig(ctx, active)
		if err != nil {
			return nil, err
		}
		return config.Canonical([]byte(snapshot))
	}
	raw, err := os.ReadFile(filepath.Join(o.opt.DataDir, "plugins", id, "config.json"))
	if errors.Is(err, os.ErrNotExist) {
		return []byte(emptyConfig), nil
	}
	if err != nil {
		return nil, err
	}
	return config.Canonical(raw)
}

func checkRuntime(dir string) error {
	lock, err := oslock.TryLock(filepath.Join(dir, wire.RuntimeLockFile))
	if errors.Is(err, oslock.ErrLocked) {
		return precondition("plugin process still holds runtime.lock")
	}
	if err != nil {
		return err
	}
	return lock.Unlock()
}
