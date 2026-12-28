package slots

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/host"
)

// startInstances 按本次 Adapter 声明启动有权接管的实例。
func (c *Instances) startInstances(ctx context.Context, running *runningComponent, raw []byte) error {
	// 1. 只为已绑定远程服务的 Adapter 启动实例，持逐插件锁协调实例归属。
	if running.remote == nil {
		return nil
	}
	unlock := c.registry.store.Component.LockPlugin(running.id)
	defer unlock()

	// 2. 内置 Adapter 使用运行时配置并直接启动实例。
	if group, exists := c.runtimeAdapters[running.install.AdapterID]; exists {
		c.SetAdapterDefaults()
		for id, configuration := range group.Instances {
			if err := running.remote.StartInstance(ctx, id, configuration); err != nil {
				return err
			}
		}
		return nil
	}

	// 3. 其他 Adapter 先绑定所选组件，再按实例 Schema 校正本次生效的设置。
	owned, err := c.settings.BindAdapter(running.install.AdapterID, running.id)
	if err != nil || !owned {
		return err
	}

	schema, problems := configschema.Parse(raw)
	if len(problems) != 0 {
		return fmt.Errorf("adapter instance schema: %v", problems)
	}
	instances, diagnostics, err := c.settings.PrepareInstances(running.install.AdapterID, schema)
	if err != nil {
		return err
	}

	// 4. 记录配置诊断并发布缺省实例，再启动当前仍允许启动的实例。
	var failures []error
	for _, problem := range diagnostics {
		if c.settings.CodeInstance(running.install.AdapterID, problem.InstanceID) {
			failures = append(failures, fmt.Errorf("%s: %s", problem.Path, problem.Reason))
			continue
		}
		slog.Error(fmt.Sprintf("Invalid configuration at %s for instance %s of component %s: %s", problem.Path, problem.InstanceID, running.id, problem.Reason), "plugin_id", running.id, "instance_id", problem.InstanceID, "path", problem.Path, "reason", problem.Reason)
		for id := range c.settings.Settings().Adapters[running.install.AdapterID].Instances {
			if problem.InstanceID == "" || problem.InstanceID == id {
				running.remote.RecordFailure(id, problem.Path+": "+problem.Reason)
			}
		}
	}

	c.SetAdapterDefaults()
	for id, configuration := range instances {
		if c.stoppedInstances[[2]string{running.id, id}] {
			continue
		}
		if err := running.remote.StartInstance(ctx, id, configuration); err != nil {
			if c.settings.CodeInstance(running.install.AdapterID, id) {
				failures = append(failures, fmt.Errorf("start instance %s: %w", id, err))
				continue
			}
			slog.Error(fmt.Sprintf("Failed to start instance %s of component %s: %v", id, running.id, err), "plugin_id", running.id, "instance_id", id, "error", err)
		}
	}
	return errors.Join(failures...)
}

// SetAdapterDefaults 发布文件设置和内置 Adapter 的默认实例。
func (c *Instances) SetAdapterDefaults() {
	defaults := c.settings.Settings().DefaultInstances()
	for id, group := range c.runtimeAdapters {
		if group.DefaultInstance != "" {
			defaults[id] = group.DefaultInstance
		} else if len(group.Instances) == 1 {
			for instance := range group.Instances {
				defaults[id] = instance
			}
		}
	}
	c.adapters.SetDefaults(defaults)
}

// InstanceStatus 读取当前 Adapter 绑定所见的指定实例状态。
func (c *Instances) InstanceStatus(ctx context.Context, id, instance string) (string, string, error) {
	status, message := "stopped", ""
	err := c.queue.Do(ctx, func(context.Context) error {
		if running := c.registry.current(id); running != nil && running.bound && running.remote != nil {
			status, message = running.remote.InstanceStatus(instance)
		} else if c.registry.State(id) == host.StateDegraded.String() {
			status, message = "failed", "adapter session is degraded"
		}
		return nil
	})
	return status, message, err
}

// RecordInstanceFailure 关联当前 Adapter Session 的实例配置故障。
func (c *Instances) RecordInstanceFailure(ctx context.Context, id, instance, message string) error {
	return c.queue.Do(ctx, func(context.Context) error {
		if running := c.registry.current(id); running != nil && running.bound && running.remote != nil {
			running.remote.RecordFailure(instance, message)
			return nil
		}
		return fmt.Errorf("adapter is not running: %s", id)
	})
}

// StartInstance 在当前 Adapter Session 启动实例并撤销运行期停用选择。
func (c *Instances) StartInstance(ctx context.Context, id, instance string, configuration json.RawMessage) error {
	return c.queue.Do(ctx, func(ctx context.Context) error {
		running := c.registry.current(id)
		if running == nil || !running.bound || running.remote == nil {
			return fmt.Errorf("adapter is not running: %s", id)
		}
		if err := running.remote.StartInstance(ctx, instance, configuration); err != nil {
			return err
		}
		delete(c.stoppedInstances, [2]string{id, instance})
		return nil
	})
}

// StopInstance 保留运行期停用选择并停止已绑定实例。
func (c *Instances) StopInstance(ctx context.Context, id, instance string) error {
	return c.queue.Do(ctx, func(ctx context.Context) error {
		c.stoppedInstances[[2]string{id, instance}] = true
		if running := c.registry.current(id); running != nil && running.bound && running.remote != nil {
			return running.remote.StopInstance(ctx, instance)
		}
		return fmt.Errorf("adapter is not running: %s", id)
	})
}

// ForgetInstance 移除已删除实例的停用选择与失败诊断。
func (c *Instances) ForgetInstance(ctx context.Context, id, instance string) error {
	return c.queue.Do(ctx, func(context.Context) error {
		delete(c.stoppedInstances, [2]string{id, instance})
		if running := c.registry.current(id); running != nil && running.bound && running.remote != nil {
			running.remote.ForgetFailure(instance)
		}
		return nil
	})
}

// ForgetInstanceFailure 在配置保存后清除旧失败诊断，保留运行期停用选择。
func (c *Instances) ForgetInstanceFailure(ctx context.Context, id, instance string) error {
	return c.queue.Do(ctx, func(context.Context) error {
		if running := c.registry.current(id); running != nil && running.bound && running.remote != nil {
			running.remote.ForgetFailure(instance)
		}
		return nil
	})
}

// RestartInstance 重新核对开发 Adapter 设置后替换指定实例。
func (c *Instances) RestartInstance(ctx context.Context, id, instanceID string) error {
	entry, _ := c.registry.Development(id)
	adapterID := entry.Manifest.AdapterID
	running := c.registry.current(id)
	if running == nil || !running.bound || running.remote == nil {
		return fmt.Errorf("adapter %s is not running", adapterID)
	}

	// 1. 核对归属与新配置，再允许停止旧实例。
	schema, problems := configschema.Parse(entry.Binding.Resources.AdapterConfigSchema)
	if len(problems) != 0 {
		return fmt.Errorf("adapter instance schema: %v", problems)
	}
	owned, err := c.settings.BindAdapter(adapterID, id)
	if err != nil {
		return err
	}
	if !owned {
		return fmt.Errorf("adapter %s configuration belongs to another component", adapterID)
	}
	instances, diagnostics, err := c.settings.PrepareInstances(adapterID, schema)
	if err != nil {
		return err
	}
	for _, problem := range diagnostics {
		if problem.InstanceID == "" || problem.InstanceID == instanceID {
			return fmt.Errorf("instance %s: %s: %s", instanceID, problem.Path, problem.Reason)
		}
	}

	// 2. 当前设置仍有该实例时，使用复核后的配置启动它。
	if err := running.remote.StopInstance(ctx, instanceID); err != nil {
		var detail *validate.Error
		if !errors.As(err, &detail) || detail.Code != pb.ErrorCode_ERROR_CODE_NOT_FOUND {
			return err
		}
	}
	c.SetAdapterDefaults()
	if configuration, exists := instances[instanceID]; exists {
		return running.remote.StartInstance(ctx, instanceID, configuration)
	}
	return nil
}
