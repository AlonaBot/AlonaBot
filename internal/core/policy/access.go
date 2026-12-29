package policy

import (
	"context"
	"regexp"

	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
)

// instanceNamePattern 校验 Adapter 实例名称的字符集；各入口先检查长度。
var instanceNamePattern = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// InstanceAccess 表示组件允许访问的 Adapter 实例范围。
type InstanceAccess struct {
	All       bool     `json:"all"`
	Instances []string `json:"instances"`
}

// InstanceAccess 核对安装状态后读取组件允许访问的 Adapter 实例范围。
func (s *CommandBatch) InstanceAccess(ctx context.Context, pluginID string) (InstanceAccess, error) {
	if _, err := s.Catalog.Installed(ctx, pluginID); err != nil {
		return InstanceAccess{}, err
	}
	all, instances, err := s.Policy.store.Component.AdapterInstanceAccess(ctx, pluginID)
	if instances == nil {
		instances = []string{}
	}
	return InstanceAccess{All: all, Instances: instances}, err
}

// SetInstanceAccess 校验实例名并在组件锁内更新实例许可，成功后通知命令视图刷新。
func (s *CommandBatch) SetInstanceAccess(ctx context.Context, pluginID string, access InstanceAccess) error {
	for _, id := range access.Instances {
		if len(id) > validate.MaxPluginIDLen || !instanceNamePattern.MatchString(id) {
			return problem.Invalid("invalid adapter instance name")
		}
	}

	unlock := s.Locks.Lock(pluginID)
	defer unlock()
	if _, err := s.Catalog.Installed(ctx, pluginID); err != nil {
		return err
	}
	if err := s.Policy.store.Component.SetAdapterInstanceAccess(ctx, pluginID, access.All, access.Instances); err != nil {
		return err
	}
	if s.Policy.commandsChanged != nil {
		s.Policy.commandsChanged()
	}
	return nil
}

// InstalledCommandOverrides 先读取全量命令覆盖，再按当前未卸载组件过滤，避免卸载清理后仍返回空组件。
func (s *CommandBatch) InstalledCommandOverrides(ctx context.Context) ([]string, map[string]CommandOverrides, error) {
	overrides, err := s.Policy.AllCommandOverrides(ctx)
	if err != nil {
		return nil, nil, err
	}
	installs, err := s.Policy.store.Component.Installs(ctx)
	if err != nil {
		return nil, nil, err
	}
	pluginIDs := make([]string, 0, len(installs))
	for _, in := range installs {
		if !in.Uninstalled {
			pluginIDs = append(pluginIDs, in.PluginID)
		}
	}
	return pluginIDs, overrides, nil
}
