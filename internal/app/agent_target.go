package app

import (
	"context"

	"github.com/AlonaBot/AlonaBot/internal/core/state"
)

// agentID 返回首个尚未卸载的 Agent 组件 ID，没有 Agent 时返回空串。
func (a *assembly) agentID(ctx context.Context) (string, error) {
	installed, err := a.store.Installs(ctx)
	if err != nil {
		return "", err
	}
	for _, component := range installed {
		if component.Role == state.RoleAgent && !component.Uninstalled {
			return component.PluginID, nil
		}
	}
	return "", nil
}
