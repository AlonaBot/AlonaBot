package apply

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/AlonaBot/AlonaBot/internal/core/component/catalog"
	"github.com/AlonaBot/AlonaBot/internal/core/diagnostics"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
)

// PluginResources 汇总当前组件的配置与实例 Schema 及翻译文件。
type PluginResources struct {
	I18n           map[string]json.RawMessage `json:"i18n"`
	Messages       map[string]json.RawMessage `json:"messages"`
	ConfigSchema   json.RawMessage            `json:"config_schema"`
	InstanceSchema json.RawMessage            `json:"instance_schema"`
	Error          string                     `json:"error,omitempty"`
}

// RereadPluginResources 仅在首次读取失败时等待该组件完成更新，卸载后返回 ErrNotFound。
func (s *Editor) RereadPluginResources(ctx context.Context, id string) (PluginResources, error) {
	unlock := s.Locks.Lock(id)
	defer unlock()
	in, err := s.Store.Component.GetInstall(ctx, id)
	if err != nil {
		return PluginResources{}, err
	}
	if in.Uninstalled {
		return PluginResources{}, database.ErrNotFound
	}
	return s.ReadPluginResources(in)
}

// TranslationFiles 读取指定版本的翻译，开发组件同时返回同一份开发描述中的配置声明。
func (s *Editor) TranslationFiles(in component.Install) (json.RawMessage, map[string][]byte, error) {
	if in.Source == component.DevelopmentSource {
		return s.Projection.DevelopmentConfig(in.PluginID)
	}
	files, err := catalog.InstalledTranslations(s.Catalog.Directory(in))
	return nil, files, err
}

// ReadPluginResources 只读取安装记录指向的静态资源，不查询配置值或运行状态。
func (s *Editor) ReadPluginResources(in component.Install) (PluginResources, error) {
	// 1. 保留各语言实际声明的字段，按文件名固定多个文件损坏时报告的首个错误。
	raw, files, err := s.TranslationFiles(in)
	if err != nil {
		return PluginResources{}, err
	}
	result := PluginResources{I18n: make(map[string]json.RawMessage), Messages: make(map[string]json.RawMessage)}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		var roots map[string]json.RawMessage
		if err := json.Unmarshal(files[name], &roots); err != nil {
			return PluginResources{}, fmt.Errorf("read translations %s: %w", name, err)
		}
		tag := strings.TrimSuffix(name, ".json")
		if value, ok := roots["config"]; ok {
			result.I18n[tag] = value
		}
		if value, ok := roots["messages"]; ok {
			result.Messages[tag] = value
		}
	}

	// 2. 表单沿用单组件接口的规范化结果，静态 WebUI 只有翻译。
	if in.Role != component.RoleWebUI || in.Entrypoint != "" {
		result.ConfigSchema, err = s.configSchema(in, raw)
		if err != nil {
			return PluginResources{}, err
		}
	}
	if in.Role == component.RoleAdapter {
		schema, err := s.Projection.InstanceSchemaForInstall(in)
		if err != nil {
			return PluginResources{}, err
		}
		result.InstanceSchema = schema.Canonical()
	}
	// 可选文件缺失也可能是更新或卸载移走了整个版本目录。
	if in.Source != component.DevelopmentSource {
		if _, err := os.Stat(s.Catalog.Directory(in)); err != nil {
			return PluginResources{}, err
		}
	}
	return result, nil
}

// AllPluginResources 汇总未卸载组件的表单与全部语言，单个组件失败时保留其他组件的结果。
func (s *Editor) AllPluginResources(ctx context.Context) (map[string]PluginResources, error) {
	installs, err := s.Store.Component.Installs(ctx)
	if err != nil {
		return nil, err
	}
	plugins := make(map[string]PluginResources, len(installs))
	for _, in := range installs {
		if in.Uninstalled {
			continue
		}
		resources, err := s.ReadPluginResources(in)
		if err != nil {
			resources, err = s.RereadPluginResources(ctx, in.PluginID)
			if errors.Is(err, database.ErrNotFound) {
				continue
			}
			if err != nil {
				message := diagnostics.RedactText(diagnostics.OmitURLQueries(err.Error()))
				slog.Error("Core could not read component resources", "plugin_id", in.PluginID, "error", message)
				resources = PluginResources{I18n: map[string]json.RawMessage{}, Messages: map[string]json.RawMessage{}, Error: message}
			}
		}
		plugins[in.PluginID] = resources
	}
	return plugins, nil
}
