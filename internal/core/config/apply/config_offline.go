package apply

import (
	"context"
	"errors"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	"github.com/AlonaBot/AlonaBot/internal/core/host"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/secret"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
)

// configOffline 只接受没有运行槽或已经失败、停止的组件，排除启动和交接阶段。
func (s *Editor) configOffline(id string) bool {
	state := s.Projection.State(id)
	return state == "" || state == host.StateDegraded.String() || state == host.StateStopped.String()
}

// applyOfflineConfig 在管理锁内提交当前代次的修订，启动失败仍保留这份编辑基线。
func (s *Editor) applyOfflineConfig(ctx context.Context, in component.Install, operation component.ConfigOperation, current component.ConfigRevision, plain []byte) (component.ConfigOperation, error) {
	// 1. 普通恢复要求配置已经补齐且校正，按明文比较以忽略秘密引用的变化。
	id := in.PluginID
	var enabled bool
	schema, err := s.Schema(ctx, id)
	if err != nil {
		return s.failConfig(ctx, operation, preparationFailed, err)
	}
	if len(schema) == 0 {
		schema = []byte("{}")
	}
	declaration, _ := configschema.Parse(schema)
	corrected, corrections, err := declaration.Correct(plain)
	if err != nil {
		return s.failConfig(ctx, operation, preparationFailed, err)
	}
	secrets := secret.New(s.Store.Component)
	old, err := secrets.Resolve(ctx, id, []byte(current.ConfigJSON))
	if err != nil {
		return s.failConfig(ctx, operation, preparationFailed, err)
	}
	mode, paths, err := declaration.Changes(old, corrected)
	if err != nil {
		return s.failConfig(ctx, operation, preparationFailed, err)
	}
	operation.Mode = string(configschema.ReloadRestart)
	operation.ChangedPaths = configJSON(paths)
	if mode == configschema.ReloadNone {
		operation.Revision = current.Revision
		operation.ConfigJSON, operation.Corrections = current.ConfigJSON, current.Corrections
	} else {
		// 2. 复用 Pending 中仍有效的秘密引用，校正产生的新值也按声明抽取。
		operation.Corrections = configJSON(corrections)
		operation, err = s.saveConfigCandidate(ctx, operation, schema, corrected, []byte(operation.ConfigJSON))
		if err != nil {
			return s.failConfig(ctx, operation, preparationFailed, err)
		}
	}

	// 3. 在运行队列中复核运行槽，避免自动重启已读取旧修订时再发布新值。
	err = s.Queue.Do(ctx, func(ctx context.Context) error {
		if !s.configOffline(id) {
			return problem.Precondition("component is changing runtime state")
		}
		var commitErr error
		enabled, commitErr = s.Store.Component.Enabled(ctx, id)
		if commitErr != nil {
			return commitErr
		}
		event := offlineDisabled
		if enabled {
			event = offlineEnabled
		} else {
			operation.Mode = string(configschema.ReloadNone) // 停用的组件不会因此启动。
		}
		if err := advance(&operation, event); err != nil {
			return err
		}
		operation, commitErr = s.commitConfig(context.WithoutCancel(ctx), operation, current)
		return commitErr
	})
	if err != nil || !enabled {
		return operation, err
	}
	if operation.ErrorMessage != "" && in.Source == component.DevelopmentSource {
		return s.failConfig(ctx, operation, offlineStartFailed, errors.New(operation.ErrorMessage))
	}
	if err := s.Process.Enable(ctx, id); err != nil {
		if operation.ErrorMessage != "" {
			err = errors.Join(errors.New(operation.ErrorMessage), err)
		}
		return s.failConfig(ctx, operation, offlineStartFailed, err)
	}
	return s.finishConfigStart(context.WithoutCancel(ctx), operation)
}
