package component

import (
	"context"
	"fmt"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	"github.com/AlonaBot/AlonaBot/internal/core/packages"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
)

// previewPackage 比较本机记录，只为命中同一来源的声明判断版本。
func (s *Installer) previewPackage(ctx context.Context, m *manifest.Manifest, commit, recommended string, review packages.InstallReview) (Package, error) {
	result := Package{
		ID: m.ID, Name: m.Name, Role: m.Role, Source: m.Source, Version: m.Version,
		Description: m.Description, Author: m.Author, AdapterID: m.AdapterID,
		Affected: review.Affected,
		Target: &packages.InstallTarget{Review: &review, ID: m.ID, Source: m.Source, Version: m.Version, Role: m.Role, AdapterID: m.AdapterID,
			Commit: commit, Platforms: m.Platforms, Adapters: m.Adapters},
	}
	if recommended != "" && m.Role == manifest.RoleAdapter {
		ok, err := (manifest.AdapterHint{Version: recommended}).Matches(m.Version)
		if err != nil {
			return result, problem.Invalid(err.Error())
		}
		if !ok {
			result.Incompatible = append(result.Incompatible, m.ID)
		}
	}
	if len(m.Adapters) == 0 {
		return result, nil
	}
	installs, err := s.Store.Installs(ctx)
	if err != nil {
		return result, problem.Failure(err)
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
