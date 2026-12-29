package policy

import (
	"context"

	"github.com/AlonaBot/AlonaBot/internal/core/component/catalog"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/shared/concurrent"
)

// InstanceAccess 表示组件允许访问的 Adapter 实例范围。
type InstanceAccess struct {
	All       bool     `json:"all"`
	Instances []string `json:"instances"`
}

// InstanceAccessEditor 核对组件的安装状态，读取和更新它允许访问的 Adapter 实例范围。
type InstanceAccessEditor struct {
	Catalog *catalog.Reader
	Locks   *concurrent.KeyedLock[string]
	Policy  *Policy
}

// Access 核对安装状态后读取组件允许访问的 Adapter 实例范围。
func (s *InstanceAccessEditor) Access(ctx context.Context, pluginID string) (InstanceAccess, error) {
	if _, err := s.Catalog.Installed(ctx, pluginID); err != nil {
		return InstanceAccess{}, err
	}
	all, instances, err := s.Policy.store.Component.AdapterInstanceAccess(ctx, pluginID)
	if instances == nil {
		instances = []string{}
	}
	return InstanceAccess{All: all, Instances: instances}, err
}

// SetAccess 校验实例名并在组件锁内更新实例许可，成功后通知命令视图刷新。
func (s *InstanceAccessEditor) SetAccess(ctx context.Context, pluginID string, access InstanceAccess) error {
	for _, id := range access.Instances {
		if !settings.ValidInstanceName(id) {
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
