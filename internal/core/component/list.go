package component

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	"github.com/AlonaBot/AlonaBot/internal/core/component/catalog"
	"github.com/AlonaBot/AlonaBot/internal/core/packages"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
)

// InstalledSummary 描述面向固定 RPC 的已安装包基础信息。
type InstalledSummary struct {
	ID      string
	Name    string
	Version string
	Role    manifest.Role
	Enabled bool
	Source  string
}

// Page 描述当前发行代次可访问的扩展页面。
type Page struct {
	ComponentID string `json:"component_id"`
	ID          string `json:"id"`
	Title       string `json:"title"`
	Icon        string `json:"icon,omitempty"`
	Entry       string `json:"entry"`
}

// Package 返回组件的公开管理状态，省略实例配置与凭证。
type Package struct {
	Target                                              *packages.InstallTarget `json:",omitempty"`
	Incompatible                                        []string                `json:",omitempty"`
	ID, AdapterID, Version, Source, PublisherKeyID, Pin string
	Role                                                manifest.Role
	Enabled, Uninstalled, Signed                        bool
	Active, State                                       string
	Name, Description, Author                           string   `json:",omitempty"` // 取自包内 plugin.yaml；读不到时省略。
	AvailableUpdate                                     string   `json:"available_update,omitempty"`
	RuntimeState                                        string   `json:",omitempty"` // 仅插件和 Agent 持久化实际运行状态。
	Warnings                                            []string `json:",omitempty"` // 仅安装结果携带清单警告。
	Affected                                            []string `json:",omitempty"` // 安装时确认的来源信任与同类替换对象。
	Pages                                               []Page   `json:"pages"`
}

// List 按安装顺序列出组件及其当前运行状态。
func (s *Inventory) List(ctx context.Context) ([]Package, error) {
	return s.ListWithPages(ctx, PageOptions{})
}

// ListWithPages 在包锁内按请求语言读取同次发布的页面。
func (s *Inventory) ListWithPages(ctx context.Context, options PageOptions) ([]Package, error) {
	installs, err := s.Catalog.Records.Installs(ctx)
	if err != nil {
		return nil, problem.Failure(err)
	}
	result := make([]Package, 0, len(installs))
	for _, install := range installs {
		unlock := s.Locks.Lock(install.PluginID)
		item, err := s.describe(ctx, install.PluginID, options)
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

// ListInstalled 列出未卸载组件的基础信息，并按组件 ID 排序；有组件正在管理变更时返回前置条件错误。
func (s *Inventory) ListInstalled(ctx context.Context) ([]InstalledSummary, error) {
	installs, err := s.Catalog.Records.Installs(ctx)
	if err != nil {
		return nil, err
	}
	result := make([]InstalledSummary, 0, len(installs))
	for _, in := range installs {
		if in.Uninstalled {
			continue
		}
		unlock, acquired := s.Locks.TryLock(in.PluginID)
		if !acquired {
			return nil, problem.Precondition("component management is in progress: " + in.PluginID)
		}
		item, err := s.installedSummary(ctx, in)
		unlock()
		if err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	slices.SortFunc(result, func(a, b InstalledSummary) int { return strings.Compare(a.ID, b.ID) })
	return result, nil
}

// InstalledSummary 返回单个已安装组件的名称、版本、角色与启用状态。
func (s *Inventory) InstalledSummary(ctx context.Context, id string) (InstalledSummary, error) {
	in, err := s.Catalog.Installed(ctx, id)
	if err != nil {
		return InstalledSummary{}, err
	}
	return s.installedSummary(ctx, in)
}

// installedSummary 合并安装记录、manifest 名称与启用状态。
func (s *Inventory) installedSummary(ctx context.Context, in component.Install) (InstalledSummary, error) {
	m, err := s.Catalog.Manifest(ctx, in.PluginID)
	if err != nil {
		return InstalledSummary{}, err
	}
	enabled, err := s.Catalog.Records.Enabled(ctx, in.PluginID)
	if err != nil {
		return InstalledSummary{}, err
	}
	return InstalledSummary{
		ID:      in.PluginID,
		Name:    m.Name,
		Version: in.Version,
		Role:    in.Role,
		Enabled: enabled,
		Source:  in.Source,
	}, nil
}

// describe 将安装、启用和运行状态合并为公开组件记录。
func (s *Inventory) describe(ctx context.Context, id string, options PageOptions) (Package, error) {
	// 1. 读取安装记录、启用状态和 Active 代次，取得推导公开状态所需的持久信息。
	in, err := s.Catalog.Records.GetInstall(ctx, id)
	if err != nil {
		return Package{}, err
	}
	enabled, err := s.Catalog.Records.Enabled(ctx, id)
	if err != nil {
		return Package{}, err
	}
	active, err := s.Catalog.Records.Active(ctx, id)
	if err != nil {
		return Package{}, err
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
			return Package{}, err
		}
		runtimeState = status.State
		if runtimeState == component.RuntimeSuspended {
			current = "Suspended"
		}
	}

	// 3. 返回组件记录；安装包声明可读时补充展示信息和静态 WebUI 的兼容状态。
	item := Package{ID: id, Role: in.Role, AdapterID: in.AdapterID, Version: in.Version,
		Source: in.Source, PublisherKeyID: in.PublisherKeyID, Pin: in.Pin, Enabled: enabled,
		Uninstalled: in.Uninstalled, Signed: in.PublisherKeyID != "", Active: active, State: current, RuntimeState: string(runtimeState), Pages: []Page{}}

	// 展示信息只是附加字段：已卸载或目录缺失时照常返回状态。
	m, _, translations, revision, err := s.Catalog.PageSource(ctx, in)
	if err == nil {
		if enabled && !in.Uninstalled && m.Pages != nil && revision != "" {
			if in.Source != component.DevelopmentSource && len(options.Locales) > 0 {
				var readErr error
				if translations, readErr = catalog.InstalledTranslations(s.Catalog.Directory(in)); readErr != nil {
					slog.Error(fmt.Sprintf("Failed to read page translations for component %s: %v", in.PluginID, readErr), "plugin_id", in.PluginID, "error", readErr)
				}
			}
			effectiveRevision := revision
			if options.Grant != nil {
				if granted := options.Grant(in.PluginID, revision, m.Pages.Items); granted != "" {
					effectiveRevision = granted
				}
			}
			item.Pages = Links(in, m.Pages, translations, effectiveRevision, options.Locales)
		}

		item.Name, item.Description, item.Author = m.Name, m.Description, m.Author
		if enabled && !in.Uninstalled && in.Role == component.RoleWebUI && in.Entrypoint == "" && packages.CheckWebUIVersion(m) != nil {
			item.State = "Degraded"
		}
	}
	return item, nil
}
