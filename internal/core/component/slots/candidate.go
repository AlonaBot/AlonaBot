package slots

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/component/launch"
	"github.com/AlonaBot/AlonaBot/internal/core/config"
	"github.com/AlonaBot/AlonaBot/internal/core/host"
	"github.com/AlonaBot/AlonaBot/internal/core/journal"
	"github.com/AlonaBot/AlonaBot/internal/core/logging"
	"github.com/AlonaBot/AlonaBot/internal/core/packages"
	"github.com/AlonaBot/AlonaBot/internal/core/secret"
	componentstate "github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/supervisor"
)

// prepareCandidate 由运行循环独占调用，合并准备上下文与显式交接的进程资源。
func (c *Controller) prepareCandidate(ctx context.Context, operation journal.Operation) (component *runningComponent, err error) {
	id := operation.PluginID
	var running *runningComponent
	operation.BuildSpec = func(ctx context.Context, in componentstate.Install, packageDir string, boot *pb.Bootstrap) (supervisor.Spec, error) {
		parsed, err := launch.InstalledManifest(in, packageDir)
		if err != nil {
			return supervisor.Spec{}, err
		}
		spec, candidate, err := c.installedSpec(ctx, in, packageDir, parsed, boot)
		running = candidate
		return spec, err
	}
	j := journal.New(c.journalOptions())
	defer func() {
		if err != nil && component == nil && c.Registry.State(id) != "Activated" && running != nil {
			err = errors.Join(err, c.recordRuntime(context.WithoutCancel(ctx), running.install, componentstate.RuntimeFailed, "candidate failed"))
		}
	}()

	defer func() {
		if running != nil {
			c.settlePreparation(running)
		}
	}()

	// 1. 准备失败由 Journal 中止，恢复直接在当前运行循环执行。
	r, err := j.Prepare(ctx, operation)
	if err != nil {
		if r != nil {
			err = j.Abort(ctx, r, err)
		}
		return nil, err
	}

	// 2. 提交返回进程所有权，激活失败也登记诊断并交给退出观察者。
	kind := operation.Type
	keepRunning := r.KeepRunning()
	if !keepRunning {
		// 停用候选仍会激活。提前拒绝装配等待，避免首个业务请求阻塞排空。
		running.attachment.Complete(errAttachmentAbandoned)
	}

	process, err := j.Commit(ctx, r)
	if process == nil {
		running.attachment.Complete(err)
		return nil, err
	}
	c.handoff(running, process)
	running.committed = true
	if running.install.UsesRouteSnapshot() {
		if keepRunning || r.WasEnabled() {
			c.Bindings.Router.SetRouteSnapshot(id, r.Generation, process.Instance.Routes)
		} else {
			c.Bindings.Router.RemoveRouteSnapshot(id)
		}
	}
	if !keepRunning {
		// 提交只切换权威代次；先停止候选，之后显式 enable 才建立业务 Session。
		if stopErr := c.Stop(id, pb.StopReason_STOP_REASON_DISABLE); stopErr != nil {
			return running, errors.Join(err, stopErr)
		}
		return nil, err
	}
	if running.instance.State() == host.StateDegraded {
		running.failure = running.instance.Err()
		running.attachment.Complete(running.failure)
		c.Registry.publish(running)
		return running, err
	}
	degraded := func(cause error) (*runningComponent, error) {
		// 元数据已提交，装配失败沿同一 Degraded 状态交还资源，保留管理员恢复入口。
		failure := errors.Join(err, cause)
		closeErr := c.degrade(running, failure)
		slog.Log(context.Background(), logging.LevelCritical, fmt.Sprintf("Failed to assemble committed generation %s for component %s during operation %s: %v", r.Generation, id, r.OpID, failure), "plugin_id", id, "op_id", r.OpID, "generation_id", r.Generation, "kind", kind, "error", failure)
		return running, errors.Join(failure, closeErr, c.recordRuntime(context.WithoutCancel(ctx), running.install, componentstate.RuntimeFailed, "candidate assembly failed"))
	}

	// 3. ACTIVATED 成功后发布业务入口，再启动 Adapter 实例。
	if err := c.Bindings.attach(ctx, running); err != nil {
		return degraded(err)
	}
	var instanceSchema []byte
	if running.install.Role == componentstate.RoleAdapter {
		directory, directoryErr := launch.InstalledDirectory(c.Registry.dir, running.install)
		if directoryErr != nil {
			return degraded(directoryErr)
		}
		var readErr error
		instanceSchema, readErr = os.ReadFile(filepath.Join(directory, "adapter_config_schema.json"))
		if readErr != nil {
			return degraded(readErr)
		}
	}
	if startErr := c.Instances.startInstances(ctx, running, instanceSchema); startErr != nil {
		return degraded(startErr)
	}
	mode := string(kind)
	if kind == componentstate.JournalFirstInstall {
		mode = "new"
	}
	pid := process.Process.Pid()
	logComponentStarted(running.install, r.Generation, mode, pid)
	return running, err
}

// startReinstalled 在启用更换过程序包的重装组件时，从保留代次准备新快照。
// 与原代次程序相同的重装按普通启动恢复。
func (c *Controller) startReinstalled(ctx context.Context, in componentstate.Install) (bool, error) {
	if !in.UsesRouteSnapshot() {
		return false, nil
	}
	enabled, err := c.Registry.store.Component.Enabled(ctx, in.PluginID)
	if err != nil || enabled {
		return false, err
	}
	active, err := c.Registry.store.Component.Active(ctx, in.PluginID)
	if err != nil || active == "" {
		return false, err
	}

	records, err := c.Registry.store.Component.Journals(ctx, in.PluginID)
	if err != nil {
		return false, err
	}
	for _, record := range records {
		if record.Phase == componentstate.JournalCommitted && record.NewGeneration == active && !bytes.Equal(record.BuildDigest, in.BuildDigest) {
			return true, c.applyCandidate(ctx, journal.Operation{Type: componentstate.JournalUpdate, PluginID: in.PluginID, EnableReinstalled: true})
		}
	}
	return false, nil
}

// journalOptions 保留当前操作内的停止与恢复路径，避免再入队列。
func (c *Controller) journalOptions() journal.Options {
	return journal.Options{Store: c.Registry.store.Component, Secrets: secret.New(c.Registry.store.Component), Config: config.New(c.Registry.store.Component, c.Registry.dir),
		Settings: c.settings, DataDir: c.Registry.dir, SessionState: func(id string) string {
			if running := c.Registry.current(id); running != nil {
				return running.view.Load().state()
			}
			return ""
		},
		Stop:   func(_ context.Context, id string, reason pb.StopReason) error { return c.Stop(id, reason) },
		Resume: c.Start, Blocked: func(id string) bool {
			running := c.Registry.current(id)
			return running != nil && running.cleanupErr != nil
		}}
}

// RecoverJournal 清理未提交的候选，保留仍持有退出门禁的组件。
func (c *Controller) RecoverJournal(ctx context.Context) ([]string, error) {
	return journal.New(c.journalOptions()).Recover(ctx)
}

// DoReload 等组件已接纳的根事件结束，再在运行队列中执行 apply；期间新到的根事件等到重载结束。
// 等待在运行队列外进行，因为未结束的 Handler 可能还要通过队列唤醒依赖的组件。开发组件重启期间保留原路由。
func (c *Controller) DoReload(ctx context.Context, id string, apply func(context.Context) error) error {
	drained, finish, err := c.Bindings.waker.BeginReload(ctx, id)
	if err != nil {
		return err
	}
	defer finish()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-c.Queue.stopping:
		return errors.New("core is stopping")
	case <-drained:
		if _, ok := c.Registry.Development(id); ok {
			defer c.Bindings.Router.RetainDevelopmentRoutes(id)()
		}
		return c.Queue.Do(ctx, apply)
	}
}

// Reload 串行激活正式组件的 Pending；缺省导入快照，开发组件沿直接停止与启动路径执行。
func (c *Controller) Reload(ctx context.Context, id string, manualMigrationApproved bool, snapshotInput []byte) error {
	return c.DoReload(ctx, id, func(ctx context.Context) error {
		// 1. 在运行循环内读取目标安装身份，以区分正式候选与开发重启。
		in, err := c.Registry.store.Component.GetInstall(ctx, id)
		if err != nil {
			return err
		}

		// 2. 开发组件先把已有 Pending 写回编辑文件，再重启并丢弃已应用的 Pending。
		if in.Source == componentstate.DevelopmentSource {
			configurations := config.New(c.Registry.store.Component, c.Registry.dir)
			pending, found, err := configurations.Pending(ctx, id)
			if err != nil {
				return err
			}
			if found {
				// 清理使用 Active 副本；先原子发布编辑文件，让之后的开发重启继续使用清理结果。
				name := filepath.Join(c.Registry.dir, "plugins", id, config.SnapshotFile)
				file, err := os.CreateTemp(filepath.Dir(name), ".config-*")
				if err != nil {
					return err
				}

				_, writeErr := file.Write(pending.ConfigJSON)
				if writeErr == nil {
					writeErr = file.Sync()
				}
				err = errors.Join(writeErr, file.Close())
				if err == nil {
					err = os.Rename(file.Name(), name)
				}
				if err != nil {
					return errors.Join(err, os.Remove(file.Name()))
				}
			}

			if err := c.Stop(id, pb.StopReason_STOP_REASON_RELOAD); err != nil {
				return err
			}
			if err := c.Start(ctx, id); err != nil {
				return err
			}

			if found {
				return configurations.Discard(ctx, id)
			}
			return nil
		}

		// 3. 正式组件走 Journal 的候选切换，沿用迁移许可与快照输入。
		return c.applyCandidate(ctx, journal.Operation{Type: componentstate.JournalReload, PluginID: id,
			ManualMigrationApproved: manualMigrationApproved, SnapshotInput: snapshotInput})
	})
}

// Update 把已预检的候选交给一次 Core 操作。
func (c *Controller) Update(ctx context.Context, id string, staged *packages.Staged, manualMigrationApproved bool) error {
	return c.DoReload(ctx, id, func(ctx context.Context) error {
		return c.applyCandidate(ctx, journal.Operation{Type: componentstate.JournalUpdate, PluginID: id,
			Staged: staged, ManualMigrationApproved: manualMigrationApproved})
	})
}

// applyCandidate 返回候选的实际提交、激活或配置同步结果；已交接的 Session 由运行槽继续持有。
func (c *Controller) applyCandidate(ctx context.Context, operation journal.Operation) error {
	_, err := c.prepareCandidate(ctx, operation)
	return err
}

// Rollback 串行准备保留代次的副本，沿用候选接入、提交与失败停止路径。
func (c *Controller) Rollback(ctx context.Context, id, generation string, manualMigrationApproved bool) error {
	return c.DoReload(ctx, id, func(ctx context.Context) error {
		return c.applyCandidate(ctx, journal.Operation{Type: componentstate.JournalRollback, PluginID: id,
			RollbackGeneration: generation, ManualMigrationApproved: manualMigrationApproved})
	})
}
