package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"

	componentops "github.com/AlonaBot/AlonaBot/internal/core/component"
	"github.com/AlonaBot/AlonaBot/internal/core/packages"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"github.com/AlonaBot/AlonaBot/internal/core/trust"
	"github.com/AlonaBot/AlonaBot/internal/shared/adminapi"
)

const (
	bundledPackagesDirectory = "packages"
	officialAdapterPrefix    = "alonabot-adapter-"
)

// bundledDirectory 从 Core 可执行文件位置推导内置包目录。
func bundledDirectory() (string, error) {
	executable, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("locate executable for bundled packages: %w", err)
	}
	return filepath.Join(filepath.Dir(executable), bundledPackagesDirectory), nil
}

// officialBundledPackage 读取内置包安装请求，确认仅对已知官方组件生效。
func officialBundledPackage(dir, id string) (adminapi.InstallRequest, error) {
	req, err := packages.BundledPackage(dir, id)
	if err != nil {
		return req, err
	}
	if trust.Source(id) == "" {
		return req, fmt.Errorf("unknown official component %q", id)
	}
	req.Confirm = true
	return req, nil
}

// preinstall 在启动循环之前登记安装和默认启用意图，由运行时恢复流程准备与提交进程。
func (c *Core) preinstall(ctx context.Context, management *componentops.Installer, dir string) error {
	// 1. 读取持久化完成标记，已完成时跳过整次预装。
	done, err := c.store.Component.Preinstalled(ctx)
	if err != nil {
		return fmt.Errorf("read preinstallation state: %w", err)
	}
	if done {
		return nil
	}

	// 2. 为尚无安装记录的内置组件登记安装与默认启用，保留管理员已有的卸载选择。
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read bundled packages: %w", err)
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !entry.IsDir() {
			continue
		}

		id := entry.Name()
		if _, exists := c.assembly.slots.Registry.Development(id); exists {
			continue
		}
		// 已有记录包括卸载选择；完成标记前中断也保留管理员的状态。
		if _, err := c.store.Component.GetInstall(ctx, id); err == nil {
			continue
		} else if !errors.Is(err, database.ErrNotFound) {
			return err
		}

		req, err := officialBundledPackage(dir, id)
		if err != nil {
			slog.Error(fmt.Sprintf("Failed to preinstall bundled component %s: %v", id, err), "plugin_id", id, "error", err)
			continue
		}
		if _, err := management.Install(ctx, componentops.Installation{InstallRequest: req}); err != nil {
			slog.Error(fmt.Sprintf("Failed to preinstall bundled component %s: %v", id, err), "plugin_id", id, "error", err)
			continue
		}
		// 预装组件默认启用；运行循环尚未接收管理回调，持久化意图后沿正常启动路径激活。
		if err := c.store.Component.SetEnabled(ctx, id, true); err != nil {
			return err
		}
	}

	// 3. 遍历结束后记录本次预装已执行；之后启动不再重试单包失败。
	if err := c.store.Component.MarkPreinstalled(ctx); err != nil {
		return fmt.Errorf("mark preinstallation complete: %w", err)
	}
	return nil
}

// configuredAdapters 在运行循环开始前登记启用意图，配置或补装错误只影响所属组件。
func (c *Core) configuredAdapters(ctx context.Context, management *componentops.Installer, bundles string) (map[string]bool, error) {
	// 1. 固定安装清单和待处理的 Adapter 顺序，供缺省绑定查找。
	installs, err := c.store.Component.Installs(ctx)
	if err != nil {
		return nil, err
	}
	groups := c.assembly.settings.Settings().Adapters
	adapterIDs := make([]string, 0, len(groups))
	for id := range groups {
		adapterIDs = append(adapterIDs, id)
	}
	slices.Sort(adapterIDs)

	// 2. 为含实例的配置组选择组件，开发组件交由稍后的开发启动流程。
	configured := make(map[string]bool)
	for _, adapterID := range adapterIDs {
		group := groups[adapterID]
		if len(group.Instances) == 0 {
			continue
		}
		id := group.Package
		// 开发 Adapter 稍后统一登记，预装阶段保留它对配置块的选择。
		if componentID, ok := c.developmentAdapters[adapterID]; ok && (id == "" || id == componentID) {
			configured[componentID] = true
			continue
		}

		if id == "" {
			// 未绑定时使用当前安装的 Adapter；只有卸载记录时保留卸载选择。
			for _, in := range installs {
				if in.Role == component.RoleAdapter && in.AdapterID == adapterID && (id == "" || !in.Uninstalled) {
					id = in.PluginID
				}
			}
			if id == "" {
				if c.embedded {
					continue
				}
				id = officialAdapterPrefix + adapterID
			}
		}

		configured[id] = true
		if err := c.configureAdapter(ctx, management, bundles, id, adapterID); err != nil {
			slog.Error(fmt.Sprintf("Failed to prepare adapter %s from component %s: %v", adapterID, id, err), "plugin_id", id, "adapter_id", adapterID, "error", err)
		}
	}
	return configured, nil
}

// configureAdapter 根据实例配置和安装记录确定 Adapter 归属，必要时登记内置安装包。
func (c *Core) configureAdapter(ctx context.Context, management *componentops.Installer, bundles, id, adapterID string) error {
	// 1. 以配置选定的组件 ID 查安装记录，缺失时安装并重新读取身份。
	in, err := c.store.Component.GetInstall(ctx, id)
	if errors.Is(err, database.ErrNotFound) && !c.embedded {
		if _, err := os.Stat(filepath.Join(bundles, id)); errors.Is(err, os.ErrNotExist) {
			err = c.installOfficialAdapter(ctx, management, id)
			if err != nil {
				return err
			}
		} else if err != nil {
			return err
		} else {
			req, err := officialBundledPackage(bundles, id)
			if err != nil {
				return err
			}
			if _, err := management.Install(ctx, componentops.Installation{InstallRequest: req}); err != nil {
				return err
			}
		}
		in, err = c.store.Component.GetInstall(ctx, id)
	}
	if err != nil {
		return err
	}

	// 2. 仅当安装记录仍有效且提供指定 Adapter ID 时才进入启用流程。
	if in.Uninstalled {
		return fmt.Errorf("configured adapter %s is uninstalled; use alonabot plugin install to install it manually", id)
	}
	if in.Role != component.RoleAdapter || in.AdapterID != adapterID {
		return fmt.Errorf("configured adapter %s does not provide adapter_id %s", id, adapterID)
	}

	// 3. 保存本次启用意图，交给后续运行循环启动。
	// 已绑定到其他组件的配置由 Settings 保留；此处只处理它选择的安装身份。
	if err := c.store.Component.SetEnabled(ctx, id, true); err != nil {
		return err
	}
	return nil
}

// installOfficialAdapter 经普通在线安装流程准备指定官方 Adapter。
func (c *Core) installOfficialAdapter(ctx context.Context, management *componentops.Installer, id string) error {
	source := trust.Source(id)
	if source == "" || !strings.HasPrefix(id, officialAdapterPrefix) {
		return fmt.Errorf("unknown official adapter %q", id)
	}
	_, err := management.Install(ctx, componentops.Installation{InstallRequest: adminapi.InstallRequest{Source: strings.TrimPrefix(source, "github.com/"), ID: id, Confirm: true}})
	return err
}
