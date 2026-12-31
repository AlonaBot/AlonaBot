package journal

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/candidate"
	"github.com/AlonaBot/AlonaBot/internal/core/config"
	"github.com/AlonaBot/AlonaBot/internal/core/packages"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/supervisor"
	"github.com/AlonaBot/AlonaBot/internal/shared/oslock"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
)

// manualMigrationRequired 提示管理员在批准候选前停用组件并备份外部数据。
func manualMigrationRequired() error {
	return &validate.Error{Code: pb.ErrorCode_ERROR_CODE_NEEDS_MANUAL_MIGRATION, Message: "disable the component, back up external data, then explicitly approve this candidate"}
}

// Prepare 完成静态检查并准备候选 Session，停在 PREPARED。
// started 落盘后的错误会返回候选，调用方须用 Abort 归还资源。
func (o *Orchestrator) Prepare(ctx context.Context, operation Operation) (*PreparedCandidate, error) {
	pluginID, operationType := operation.PluginID, operation.Type
	staged, sourceGeneration := operation.Staged, operation.RollbackGeneration

	// 1. 静态检查全部在 Journal 与停机之前，旧配置交给 SDK 迁移。
	if (operationType != component.JournalFirstInstall && operationType != component.JournalReload && operationType != component.JournalUpdate && operationType != component.JournalRollback) ||
		(operationType == component.JournalUpdate) != (staged != nil || operation.EnableReinstalled) {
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
	firstWebUIProcess := operationType == component.JournalUpdate && in.Role == component.RoleWebUI && in.Entrypoint == "" && active == "" && staged.Manifest.Entrypoint != ""
	if in.Uninstalled || in.Role == component.RoleWebUI && in.Entrypoint == "" && !firstWebUIProcess || in.Source == component.DevelopmentSource || strings.HasPrefix(active, component.DevelopmentGenerationPrefix) {
		return nil, precondition("component does not support candidate preparation")
	}
	if operationType != component.JournalFirstInstall && active == "" && !firstWebUIProcess {
		return nil, precondition("candidate preparation requires an active generation")
	}
	if operationType == component.JournalFirstInstall && active != "" {
		return nil, precondition("first install already has an active generation")
	}
	resourceOperation := operationType
	if firstWebUIProcess {
		// 程序身份仍按 UPDATE 原子切换，配置和数据库按首装准备。
		resourceOperation = component.JournalFirstInstall
	}
	records, err := o.opt.Store.Journals(ctx, pluginID)
	if err != nil {
		return nil, err
	}
	for _, record := range records {
		if record.Unfinished() {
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
	installedManifest, err := readManifest(filepath.Join(packageDir, "plugin.yaml"))
	if err != nil {
		return nil, err
	}
	target := in
	m := installedManifest
	if staged != nil {
		packageDir = staged.Dir
		m = staged.Manifest
		target.Entrypoint, target.Version, target.PublisherKeyID = m.Entrypoint, m.Version, ""
		target.BuildDigest = staged.Digest
	}
	if operationType == component.JournalRollback {
		record, err := o.rollbackSource(ctx, pluginID, sourceGeneration, active, records)
		if err != nil {
			return nil, err
		}
		target.Entrypoint, target.Version = record.Entrypoint, record.Version
		target.BuildDigest, target.PublisherKeyID = record.BuildDigest, record.PublisherKeyID
		packageDir, err = o.installedPackage(target)
		if err != nil {
			return nil, err
		}
		m, err = readManifest(filepath.Join(packageDir, "plugin.yaml"))
		if err != nil {
			return nil, err
		}
	} else {
		sourceGeneration = active
	}
	if staged == nil {
		// 暂存更新包已经过预检；其余操作从已登记的目标包读取协议。
		if err := packages.CheckProtocol(m); err != nil {
			return nil, err
		}
	}

	previousEffects, err := o.activePrepareEffects(in, active, records, installedManifest.PrepareEffects)
	if errors.Is(err, os.ErrNotExist) {
		// 旧版卸载可能没有留下清单，只有明确同意外部迁移才允许继续。
		if !operation.ManualMigrationApproved {
			return nil, errors.Join(manualMigrationRequired(), err)
		}
		previousEffects = manifest.EffectsExternal
	} else if err != nil {
		return nil, err
	}
	external := previousEffects == manifest.EffectsExternal || m.PrepareEffects == manifest.EffectsExternal
	sessionState := o.opt.SessionState(pluginID)
	if operation.ManualMigrationApproved {
		// 运行循环内复核停用意图；许可只交给本次候选，不进入持久恢复状态。
		if !external || active == "" || wasEnabled || sessionState != "" {
			return nil, precondition("manual migration requires a disabled external component with an active generation and no running session")
		}
	} else if operationType != component.JournalFirstInstall && external {
		return nil, manualMigrationRequired()
	}
	if in.Role == component.RoleAdapter {
		if err := o.trialInstances(in, packageDir); err != nil {
			return nil, err
		}
	}
	configuration, err := o.configuration(ctx, pluginID, sourceGeneration, resourceOperation)
	if err != nil {
		return nil, err
	}
	boot := &pb.Bootstrap{ProfileOverridesJson: "{}", GenerationId: "gen-" + rand.Text(), CandidateConfigJson: string(configuration),
		DatabaseDescriptor: &pb.DatabaseDescriptor{ActivationReason: activationReason(resourceOperation)}}
	spec, err := operation.BuildSpec(ctx, target, packageDir, boot)
	if err != nil {
		return nil, err
	}
	spec.NewCandidate, spec.ExpectedOld = true, active
	spec.Secrets = o.opt.Secrets
	if operationType == component.JournalRollback {
		// 来源快照中仍有历史 secret 路径，回退后继续加密保存未知字段。
		spec.KeptSecretPaths, err = o.opt.Store.GenerationSecretPaths(ctx, sourceGeneration)
		if err != nil {
			return nil, err
		}
	}
	pluginDir, err := filepath.Abs(spec.PluginDir)
	if err != nil {
		return nil, err
	}

	// 2. 记录操作身份，再取得新包的清理所有权；安装记录始终保持旧程序身份。
	r := &PreparedCandidate{OpID: "op-" + rand.Text(), Generation: boot.GenerationId, pluginDir: pluginDir,
		snapshotInput: operation.SnapshotInput, enableReinstalled: operation.EnableReinstalled}
	if resourceOperation == component.JournalFirstInstall {
		// 编辑文件可能与先行保存的 Pending 不同，提交后按文件原内容核对才能同步。
		if r.snapshotInput, err = o.installSnapshot(pluginID); err != nil {
			return nil, err
		}
	}
	if len(r.snapshotInput) == 0 && active != "" {
		previous, err := o.opt.Store.EffectiveGenerationConfig(ctx, active)
		if err != nil {
			return nil, err
		}
		r.snapshotInput = []byte(previous)
	}
	r.record = component.Journal{OpID: r.OpID, PluginID: pluginID, Kind: string(operationType), ExpectedOld: active, NewGeneration: r.Generation, Phase: component.JournalStarted,
		PackageDir: packageDir, Entrypoint: target.Entrypoint, Version: target.Version, PublisherKeyID: target.PublisherKeyID, BuildDigest: target.BuildDigest,
		WasRunning: sessionState == "Activated", WasEnabled: wasEnabled}
	if err := o.opt.Store.CreateJournal(ctx, r.record); err != nil {
		return nil, err
	}
	if staged != nil {
		if err := o.takeStagedPackage(ctx, r, staged, &spec); err != nil {
			return r, err
		}
	}

	// 3. 运行槽确认旧写入者退出并归还资源后，再核对跨代次系统锁。
	if err := o.stopForCandidate(ctx, r, pluginID, pluginDir, operationType); err != nil {
		return r, err
	}

	// 4. 数据库独立准备后登记代次。初始快照使用空对象，避免明文落入状态库。
	if err := o.prepareCandidateStorage(ctx, r, spec.Bootstrap.GetDatabaseDescriptor(), pluginID, databaseSource(records, sourceGeneration)); err != nil {
		return r, err
	}

	// 5. supervisor 只运行到 PREPARED；候选不进入普通异常恢复或业务装配。
	if err := o.prepareCandidateSession(ctx, r, spec); err != nil {
		return r, err
	}
	return r, nil
}

// stopForCandidate 确认旧组件停止并核对跨代次系统锁，再持久化 stopped_old。
func (o *Orchestrator) stopForCandidate(ctx context.Context, r *PreparedCandidate, pluginID, pluginDir string, operationType OperationType) error {
	r.stopAttempted = true
	if err := o.opt.Stop(ctx, pluginID, stopReason(operationType)); err != nil {
		return err
	}
	r.oldStopped = true
	if err := os.MkdirAll(pluginDir, 0o700); err != nil {
		return err
	}
	if err := checkRuntime(pluginDir); err != nil {
		return err
	}
	return o.save(ctx, r, component.JournalStoppedOld)
}

// prepareCandidateStorage 准备候选数据库并登记新代次，再写入 candidate_ready 以便恢复。
// databaseGeneration 为空时候选从空库开始。
func (o *Orchestrator) prepareCandidateStorage(ctx context.Context, r *PreparedCandidate, database *pb.DatabaseDescriptor, pluginID, databaseGeneration string) error {
	if err := o.prepareDatabase(ctx, r, database, databaseGeneration); err != nil {
		return err
	}
	if err := o.opt.Store.AddGeneration(ctx, pluginID, r.Generation, emptyConfig); err != nil {
		return err
	}
	r.generationOwned = true

	// Pending、旧代次与其他候选的快照持续保护已有 secret 引用。
	return o.save(ctx, r, component.JournalCandidateReady)
}

// prepareCandidateSession 将候选推进到 PREPARED。有候选数据库时先同步，再记录 prepared。
func (o *Orchestrator) prepareCandidateSession(ctx context.Context, r *PreparedCandidate, spec supervisor.Spec) error {
	if !r.KeepRunning() {
		// 停用意图跨提交保留，候选激活仅完成生命周期，不发布 HTTP 或调度。
		spec.HTTP, spec.Scheduler = nil, nil
	}
	session, err := supervisor.Prepare(ctx, o.opt.Store, spec)
	r.Session = session
	if err != nil {
		return err
	}
	r.record.SessionID = append([]byte(nil), r.Session.Registration.SessionID...)
	if r.Database != nil {
		if err := persistDatabase(r.Database.DatabasePath); err != nil {
			return err
		}
	}
	return o.save(ctx, r, component.JournalPrepared)
}

// takeStagedPackage 移入候选程序包，更新 Journal 的程序包引用和所有权，以及 spec 的可执行文件和 Bootstrap 程序包路径。
func (o *Orchestrator) takeStagedPackage(ctx context.Context, r *PreparedCandidate, staged *packages.Staged, spec *supervisor.Spec) error {
	relative, err := filepath.Rel(r.record.PackageDir, spec.Executable)
	if err != nil {
		return err
	}
	final, created, err := staged.PublishUpdate(filepath.Join(o.opt.DataDir, "packages"))
	if err != nil {
		return err
	}
	r.record.PackageDir, r.record.OwnsPackage = final, created
	spec.Executable = filepath.Join(final, relative)
	spec.Bootstrap.PackageDir = final
	// 即使请求已取消，取得的程序引用仍须登记，供 Abort 或崩溃恢复处理。
	syncErr := persistPackage(final)
	if err := errors.Join(syncErr, o.save(context.WithoutCancel(ctx), r, component.JournalStarted)); err != nil {
		return err
	}
	return nil
}

// activationReason 映射配置与数据库来源的启动原因。
func activationReason(kind OperationType) pb.ActivationReason {
	switch kind {
	case component.JournalFirstInstall:
		return pb.ActivationReason_ACTIVATION_REASON_FIRST_INSTALL
	case component.JournalReload:
		return pb.ActivationReason_ACTIVATION_REASON_RELOAD
	case component.JournalRollback:
		return pb.ActivationReason_ACTIVATION_REASON_ROLLBACK
	default:
		return pb.ActivationReason_ACTIVATION_REASON_UPDATE
	}
}

// stopReason 为原代次选择停止原因。
func stopReason(kind OperationType) pb.StopReason {
	if kind == component.JournalUpdate || kind == component.JournalRollback {
		return pb.StopReason_STOP_REASON_UPDATE
	}
	return pb.StopReason_STOP_REASON_RELOAD
}

// installedPackage 按持久安装身份定位不可变程序包目录。
func (o *Orchestrator) installedPackage(in component.Install) (string, error) {
	dir, err := filepath.Abs(o.opt.DataDir)
	if err != nil {
		return "", err
	}
	if hex.EncodedLen(len(in.BuildDigest)) < packages.DigestPrefixLength {
		return "", precondition("installed build digest is invalid")
	}
	return filepath.Join(dir, "packages", in.PluginID, packages.DirectoryName(in.Version, in.BuildDigest)), nil
}

// activePrepareEffects 从 Active 代次程序清单读取副作用声明，重装后按保留的清单回查。
func (o *Orchestrator) activePrepareEffects(in component.Install, active string, records []component.Journal, installed manifest.PrepareEffects) (manifest.PrepareEffects, error) {
	if !in.UsesRouteSnapshot() || active == "" {
		return installed, nil
	}
	for _, record := range records {
		if record.Phase != component.JournalCommitted || record.NewGeneration != active || bytes.Equal(record.BuildDigest, in.BuildDigest) {
			continue
		}
		previous := in
		previous.Version, previous.BuildDigest = record.Version, record.BuildDigest
		directory, err := o.installedPackage(previous)
		if err != nil {
			return "", err
		}
		old, err := readManifest(filepath.Join(directory, "plugin.yaml"))
		if errors.Is(err, os.ErrNotExist) {
			old, err = readManifest(filepath.Join(o.opt.DataDir, "plugins", in.PluginID, candidate.GenerationsDirectory, active, candidate.RetainedManifestFile))
		}
		if err != nil {
			return "", fmt.Errorf("read package manifest for active generation %s: %w", active, err)
		}
		return old.PrepareEffects, nil
	}
	return installed, nil
}

// readManifest 读取程序包或保留代次的 manifest 声明。
func readManifest(name string) (*manifest.Manifest, error) {
	raw, err := os.ReadFile(name)
	if err != nil {
		return nil, err
	}
	parsed, err := manifest.Parse(raw)
	if err != nil {
		return nil, err
	}
	return parsed.Manifest, nil
}

// trialInstances 用候选 Adapter Schema 预检当前实例配置。
func (o *Orchestrator) trialInstances(in component.Install, dir string) error {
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

// configuration 按操作选择 Pending、首装快照、Active 或回退来源。
func (o *Orchestrator) configuration(ctx context.Context, id, active string, kind OperationType) ([]byte, error) {
	if kind == component.JournalRollback {
		snapshot, err := o.opt.Store.GenerationConfig(ctx, active)
		if err != nil {
			return nil, err
		}
		return config.Canonical([]byte(snapshot))
	}

	// 首次启用前也能保存配置，此时 Pending 的基础代次为空。
	pending, found, err := o.opt.Config.Pending(ctx, id)
	if err != nil {
		return nil, err
	}
	if found {
		return pending.ConfigJSON, nil
	}

	switch kind {
	case component.JournalReload:
		pending, err := o.opt.Config.ImportSnapshot(ctx, id)
		return pending.ConfigJSON, err
	case component.JournalUpdate:
		snapshot, err := o.opt.Store.EffectiveGenerationConfig(ctx, active)
		if err != nil {
			return nil, err
		}
		return config.Canonical([]byte(snapshot))
	default:
		return o.installSnapshot(id)
	}
}

// installSnapshot 读取首装使用的编辑快照，文件缺失时返回空对象。
func (o *Orchestrator) installSnapshot(id string) ([]byte, error) {
	raw, err := os.ReadFile(filepath.Join(o.opt.DataDir, "plugins", id, config.SnapshotFile))
	if errors.Is(err, os.ErrNotExist) {
		return []byte(emptyConfig), nil
	}
	if err != nil {
		return nil, err
	}
	return config.Canonical(raw)
}

// checkRuntime 确认 runtime.lock 已归还，允许本次操作继续。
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
