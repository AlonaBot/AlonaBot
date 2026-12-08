package runtime

import (
	"context"

	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/telemetry"
)

// TelemetryTargets 构造运行槽与安装状态的只读采样目标。
func (c *Runtime) TelemetryTargets(ctx context.Context) ([]telemetry.Target, error) {
	installs, err := c.store.Component.Installs(ctx)
	if err != nil {
		return nil, err
	}
	targets := make([]telemetry.Target, 0, len(installs))
	seen := make(map[string]struct{}, len(installs))
	for _, in := range installs {
		if in.Uninstalled {
			continue
		}
		seen[in.PluginID] = struct{}{}
		enabled, err := c.store.Component.Enabled(ctx, in.PluginID)
		if err != nil {
			return nil, err
		}
		active, err := c.store.Component.Active(ctx, in.PluginID)
		if err != nil {
			return nil, err
		}
		current := "Stopped"
		if active == "" {
			current = "Installed"
		}
		inProcess := in.Role == component.RoleWebUI && in.Entrypoint == ""
		if enabled && inProcess {
			current = "Activated"
		} else if runningState := c.State(in.PluginID); runningState != "" {
			current = runningState
		} else if enabled && active != "" {
			current = "Degraded"
		}
		if in.Role == component.RolePlugin || in.Role == component.RoleAgent {
			status, err := c.store.Component.RuntimeStatus(ctx, in.PluginID)
			if err != nil {
				return nil, err
			}
			if status.State == component.RuntimeSuspended {
				current = "Suspended"
			}
		}

		target := telemetry.Target{
			ID:        in.PluginID,
			Role:      in.Role,
			State:     current,
			InProcess: inProcess,
			Running:   enabled && inProcess,
		}
		if running := c.current(in.PluginID); running != nil {
			target = running.view.Load().target(in.PluginID)
		}
		targets = append(targets, target)
	}

	// 补充库模式/开发模式中未登记进 installs 表的活跃组件。
	c.slots.Range(func(key, value any) bool {
		id := key.(string)
		if _, exists := seen[id]; !exists {
			targets = append(targets, value.(*runningComponent).view.Load().target(id))
		}
		return true
	})
	return targets, nil
}
