package instances

import (
	"context"
	"slices"
	"strings"

	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
)

// 实例所属 Adapter 组件的安装状态。停用与普通卸载保留实例配置，读取方据此提示。
const (
	PackageEnabled      = "enabled"
	PackageDisabled     = "disabled"
	PackageNotInstalled = "not_installed"
)

// Summary 描述单个已配置 Adapter 实例的组件归属、默认选择与运行状态。
type Summary struct {
	InstanceID   string `json:"instance_id"`
	AdapterID    string `json:"adapter_id"`
	PackageID    string `json:"package_id"`
	PackageState string `json:"package_state"` // 所属 Adapter 组件：enabled、disabled，或 not_installed（未安装或已卸载）。
	State        string `json:"state"`
	SafeError    string `json:"safe_error"`
	Default      bool   `json:"default"`
}

// ListInstances 汇总已配置 Adapter 实例的组件归属、默认选择和运行状态。
func (s *Editor) ListInstances(ctx context.Context) ([]Summary, error) {
	// 1. 在实例锁内读取安装记录和配置快照，供按平台核对实例归属与默认选择。
	s.InstanceLock.Lock()
	defer s.InstanceLock.Unlock()
	installs, err := s.Store.Component.Installs(ctx)
	if err != nil {
		return nil, err
	}
	result := make([]Summary, 0)
	current := s.Settings.Settings()
	defaults := current.DefaultInstances()

	// 2. 为各平台解析所属组件，查询组件和实例的状态，再汇总到列表。
	for adapterID, group := range current.Adapters {
		owner := group.Package
		if owner == "" {
			for _, in := range installs {
				if in.Role == component.RoleAdapter && in.AdapterID == adapterID && !in.Uninstalled {
					owner = in.PluginID
					break
				}
			}
		}

		packageState := PackageNotInstalled
		for _, in := range installs {
			if in.PluginID == owner && !in.Uninstalled {
				enabled, err := s.Store.Component.Enabled(ctx, owner)
				if err != nil {
					return nil, err
				}
				packageState = PackageDisabled
				if enabled {
					packageState = PackageEnabled
				}
			}
		}

		for id := range group.Instances {
			item := Summary{InstanceID: id, AdapterID: adapterID, PackageID: owner, PackageState: packageState, Default: defaults[adapterID] == id}
			item.State, item.SafeError, err = s.InstanceControl.InstanceStatus(ctx, owner, id)
			if err != nil {
				return nil, err
			}
			result = append(result, item)
		}
	}

	slices.SortFunc(result, func(a, b Summary) int { return strings.Compare(a.InstanceID, b.InstanceID) })
	return result, nil
}
