package manage

import (
	"context"
	"fmt"
	"slices"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
)

// InstallTarget 固定用户查看的清单身份和适配器建议。
type InstallTarget struct {
	ID, Source, Version, AdapterID, Commit string
	Role                                   manifest.Role
	Platforms                              []string
	Adapters                               []manifest.AdapterHint
}

// matches 核对预览身份和声明，生成器省略的空列表与显式空列表等价。
func (target *InstallTarget) matches(m *manifest.Manifest, commit string) bool {
	return target.ID == m.ID && target.Role == m.Role && target.Source == m.Source && target.Version == m.Version &&
		target.AdapterID == m.AdapterID && target.Commit == commit && slices.Equal(target.Platforms, m.Platforms) && slices.Equal(target.Adapters, m.Adapters)
}

// previewPackage 比较本机记录，只为命中同一来源的声明判断版本。
func (s *Service) previewPackage(ctx context.Context, m *manifest.Manifest, commit, recommended string) (Package, error) {
	result := Package{
		ID: m.ID, Name: m.Name, Role: m.Role, Source: m.Source, Version: m.Version, AdapterID: m.AdapterID,
		Target: &InstallTarget{ID: m.ID, Source: m.Source, Version: m.Version, Role: m.Role, AdapterID: m.AdapterID,
			Commit: commit, Platforms: m.Platforms, Adapters: m.Adapters},
	}
	if recommended != "" && m.Role == manifest.RoleAdapter {
		ok, err := (manifest.AdapterHint{Version: recommended}).Matches(m.Version)
		if err != nil {
			return result, invalid(err.Error())
		}
		if !ok {
			result.Incompatible = append(result.Incompatible, m.ID)
		}
	}
	if len(m.Adapters) == 0 {
		return result, nil
	}
	installs, err := s.opt.Store.Component.Installs(ctx)
	if err != nil {
		return result, failure(err)
	}
	for _, h := range m.Adapters {
		for _, in := range installs {
			if in.Uninstalled || in.Role != manifest.RoleAdapter || in.AdapterID != h.AdapterID || h.Source == "" || in.Source != h.Source {
				continue
			}
			ok, err := h.Matches(in.Version)
			if err != nil {
				return result, fmt.Errorf("compare %s version: %w", in.PluginID, err)
			}
			if !ok {
				result.Incompatible = append(result.Incompatible, in.PluginID)
			}
		}
	}
	return result, nil
}
