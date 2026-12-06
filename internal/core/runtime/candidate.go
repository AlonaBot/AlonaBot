package runtime

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/config"
	"github.com/AlonaBot/AlonaBot/internal/core/host"
	"github.com/AlonaBot/AlonaBot/internal/core/journal"
	"github.com/AlonaBot/AlonaBot/internal/core/logging"
	"github.com/AlonaBot/AlonaBot/internal/core/packages"
	"github.com/AlonaBot/AlonaBot/internal/core/secret"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/core/supervisor"
)

// prepareCandidate 由运行循环独占调用，合并准备上下文与显式交接的进程资源。
func (c *Runtime) prepareCandidate(ctx context.Context, id string, prepare func(context.Context, *journal.Orchestrator) (*journal.Result, error)) (component *runningComponent, err error) {
	var running *runningComponent
	operation := c.journalOptions()
	operation.Spec = func(ctx context.Context, in state.Install, packageDir string, boot *pb.Bootstrap) (supervisor.Spec, error) {
		spec, candidate, err := c.installedSpec(ctx, in, packageDir, boot)
		running = candidate
		return spec, err
	}
	j := journal.New(operation)
	defer func() {
		if err != nil && component == nil && c.State(id) != "Activated" && running != nil {
			err = errors.Join(err, c.recordRuntime(context.WithoutCancel(ctx), running.install, state.RuntimeFailed, "candidate failed"))
		}
	}()

	defer func() {
		if running != nil {
			c.settlePreparation(running)
		}
	}()

	// 1. 准备失败由 Journal 中止，恢复直接在当前运行循环执行。
	r, err := prepare(ctx, j)
	if err != nil {
		if r != nil {
			err = j.Abort(ctx, r, err)
		}
		return nil, err
	}

	record, err := c.store.GetJournal(ctx, r.OpID)
	if err != nil {
		return nil, j.Abort(ctx, r, err)
	}
	kind := journal.Kind(record.Kind)

	// 2. 提交返回进程所有权，激活失败也登记诊断并交给退出观察者。
	process, err := j.Commit(ctx, r)
	if process == nil {
		return nil, err
	}
	c.handoff(running, process)
	running.committed = true
	if HasInstalledRoutes(running.install) {
		if kind == journal.KindFirstInstall || record.WasEnabled {
			c.router.SetRouteSnapshot(id, r.Generation, r.Session.Registration.Register.GetRoutes())
		} else {
			c.router.RemoveRouteSnapshot(id)
		}
	}
	if !r.KeepRunning() {
		// 提交只切换权威代次；先停止候选，之后显式 enable 才建立业务 Session。
		if stopErr := c.Stop(id, pb.StopReason_STOP_REASON_DISABLE); stopErr != nil {
			return running, errors.Join(err, stopErr)
		}
		return nil, err
	}
	if running.instance.State() == host.StateDegraded {
		running.failure = running.instance.Err()
		c.publish(running)
		return running, err
	}
	degraded := func(cause error) (*runningComponent, error) {
		// 元数据已提交，装配失败沿同一 Degraded 状态交还资源，保留管理员恢复入口。
		failure := errors.Join(err, cause)
		closeErr := c.degrade(running, failure)
		slog.Log(ctx, logging.LevelCritical, fmt.Sprintf("Failed to assemble committed generation %s for component %s during operation %s: %v", r.Generation, id, r.OpID, failure), "plugin_id", id, "op_id", r.OpID, "generation_id", r.Generation, "kind", kind, "error", failure)
		return running, errors.Join(failure, closeErr, c.recordRuntime(context.WithoutCancel(ctx), running.install, state.RuntimeFailed, "candidate assembly failed"))
	}

	// 3. ACTIVATED 成功后发布业务入口，再启动 Adapter 实例。
	if attachErr := c.attach(ctx, running); attachErr != nil {
		return degraded(attachErr)
	}
	var instanceSchema []byte
	if running.install.Role == state.RoleAdapter {
		directory, directoryErr := InstalledDirectory(c.dir, running.install)
		if directoryErr != nil {
			return degraded(directoryErr)
		}
		var readErr error
		instanceSchema, readErr = os.ReadFile(filepath.Join(directory, "adapter_config_schema.json"))
		if readErr != nil {
			return degraded(readErr)
		}
	}
	if startErr := c.startInstances(ctx, running, instanceSchema); startErr != nil {
		return degraded(startErr)
	}
	mode := string(kind)
	if kind == journal.KindFirstInstall {
		mode = "new"
	}
	pid := process.Process.Pid()
	logComponentStarted(running.install, r.Generation, mode, pid)
	return running, err
}

// journalOptions 保留当前操作内的停止与恢复路径，避免再入队列。
func (c *Runtime) journalOptions() journal.Options {
	return journal.Options{Store: c.store, Secrets: secret.New(c.store), Config: config.New(c.store, c.dir),
		Settings: c.settings, DataDir: c.dir, State: c.State,
		Stop:   func(_ context.Context, id string, reason pb.StopReason) error { return c.Stop(id, reason) },
		Resume: c.Start, Blocked: func(id string) bool {
			running := c.current(id)
			return running != nil && running.cleanupErr != nil
		}}
}

// RecoverJournal 清理未提交的候选，保留仍持有退出门禁的组件。
func (c *Runtime) RecoverJournal(ctx context.Context) ([]string, error) {
	return journal.New(c.journalOptions()).Recover(ctx)
}

// Reload 串行激活正式组件的 Pending；缺省导入快照，开发组件沿直接停止与启动路径执行。
func (c *Runtime) Reload(ctx context.Context, id string, manualMigrationApproved bool, snapshotInput []byte) error {
	return c.Do(ctx, func(ctx context.Context) error {
		in, err := c.store.GetInstall(ctx, id)
		if err != nil {
			return err
		}
		if in.Source == devSource {
			configurations := config.New(c.store, c.dir)
			pending, found, err := configurations.Pending(ctx, id)
			if err != nil {
				return err
			}
			if found {
				// 清理使用 Active 副本；先原子发布编辑文件，让之后的开发重启继续使用清理结果。
				name := filepath.Join(c.dir, "plugins", id, "config.json")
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
		return c.applyCandidate(ctx, id, func(ctx context.Context, j *journal.Orchestrator) (*journal.Result, error) {
			return j.Prepare(ctx, id, journal.KindReload, nil, manualMigrationApproved, snapshotInput)
		})
	})
}

// Update 把已预检的候选交给一次 Core 操作。
func (c *Runtime) Update(ctx context.Context, id string, staged *packages.Staged, manualMigrationApproved bool) error {
	return c.Do(ctx, func(ctx context.Context) error {
		return c.applyCandidate(ctx, id, func(ctx context.Context, j *journal.Orchestrator) (*journal.Result, error) {
			return j.Prepare(ctx, id, journal.KindUpdate, staged, manualMigrationApproved, nil)
		})
	})
}

// applyCandidate 返回候选的实际提交、激活或配置同步结果；已交接的 Session 由运行槽继续持有。
func (c *Runtime) applyCandidate(ctx context.Context, id string, prepare func(context.Context, *journal.Orchestrator) (*journal.Result, error)) error {
	_, err := c.prepareCandidate(ctx, id, prepare)
	return err
}

// Rollback 串行准备保留代次的副本，沿用候选接入、提交与失败停止路径。
func (c *Runtime) Rollback(ctx context.Context, id, generation string, manualMigrationApproved bool) error {
	return c.Do(ctx, func(ctx context.Context) error {
		return c.applyCandidate(ctx, id, func(ctx context.Context, j *journal.Orchestrator) (*journal.Result, error) {
			return j.PrepareRollback(ctx, id, generation, manualMigrationApproved)
		})
	})
}
