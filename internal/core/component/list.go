package component

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/AlonaBot/AlonaBot/internal/core/packages"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/shared/adminapi"
)

// List 按安装顺序列出组件及其当前运行状态。
func (s *Inventory) List(ctx context.Context) ([]adminapi.Package, error) {
	return s.ListWithPages(ctx, nil)
}

// ListWithPages 在包锁内按请求语言读取同次发布的页面。
func (s *Inventory) ListWithPages(ctx context.Context, decorate PageLinks) ([]adminapi.Package, error) {
	installs, err := s.Catalog.Records.Installs(ctx)
	if err != nil {
		return nil, problem.Failure(err)
	}
	result := make([]adminapi.Package, 0, len(installs))
	for _, install := range installs {
		unlock := s.Locks.Lock(install.PluginID)
		item, err := s.describe(ctx, install.PluginID, decorate)
		if err == nil {
			_, version, candidateErr := s.bundledUpdate(ctx, install.PluginID)
			if candidateErr != nil {
				slog.Error(fmt.Sprintf("Rejected the bundled update for component %s: %v", install.PluginID, candidateErr), "plugin_id", install.PluginID, "error", candidateErr)
			} else {
				item.AvailableUpdate = version
			}
		}
		unlock()
		if err != nil {
			return nil, problem.Failure(err)
		}
		result = append(result, item)
	}
	return result, nil
}

// describe 将安装、启用和运行状态合并为公开组件记录。
func (s *Inventory) describe(ctx context.Context, id string, decorate PageLinks) (adminapi.Package, error) {
	// 1. 读取安装记录、启用状态和 Active 代次，取得推导公开状态所需的持久信息。
	in, err := s.Catalog.Records.GetInstall(ctx, id)
	if err != nil {
		return adminapi.Package{}, err
	}
	enabled, err := s.Catalog.Records.Enabled(ctx, id)
	if err != nil {
		return adminapi.Package{}, err
	}
	active, err := s.Catalog.Records.Active(ctx, id)
	if err != nil {
		return adminapi.Package{}, err
	}

	// 2. 结合运行状态和静态 WebUI 规则确定当前状态，插件或 Agent 的显式挂起优先展示。
	current := "Stopped"
	if active == "" && !in.Uninstalled {
		current = "Installed"
	}
	if enabled && !in.Uninstalled && in.Role == component.RoleWebUI && in.Entrypoint == "" {
		current = "Activated"
	} else if running := s.State(id); running != "" {
		current = running
	} else if enabled && active != "" && !in.Uninstalled {
		current = "Degraded"
	}

	var runtimeState component.RuntimeState
	if in.Role == component.RolePlugin || in.Role == component.RoleAgent {
		status, err := s.Catalog.Records.RuntimeStatus(ctx, id)
		if err != nil {
			return adminapi.Package{}, err
		}
		runtimeState = status.State
		if runtimeState == component.RuntimeSuspended {
			current = "Suspended"
		}
	}

	// 3. 返回组件记录；安装包声明可读时补充展示信息和静态 WebUI 的兼容状态。
	item := adminapi.Package{ID: id, Role: in.Role, AdapterID: in.AdapterID, Version: in.Version,
		Source: in.Source, PublisherKeyID: in.PublisherKeyID, Pin: in.Pin, Enabled: enabled,
		Uninstalled: in.Uninstalled, Signed: in.PublisherKeyID != "", Active: active, State: current, RuntimeState: string(runtimeState), Pages: []adminapi.Page{}}

	// 展示信息只是附加字段：已卸载或目录缺失时照常返回状态。
	m, _, translations, revision, err := s.Catalog.PageSource(ctx, in)
	if err == nil {
		if enabled && !in.Uninstalled && m.Pages != nil && revision != "" {
			if decorate != nil {
				item.Pages = decorate(in, m.Pages, translations, revision)
			} else {
				item.Pages = Links(in, m.Pages, translations, revision, nil)
			}
		}

		item.Name, item.Description, item.Author = m.Name, m.Description, m.Author
		if enabled && !in.Uninstalled && in.Role == component.RoleWebUI && in.Entrypoint == "" && packages.CheckWebUIVersion(m) != nil {
			item.State = "Degraded"
		}
	}
	return item, nil
}
