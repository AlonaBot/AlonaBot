package slots

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	"github.com/AlonaBot/AlonaBot/internal/core/component/launch"
	coreoptions "github.com/AlonaBot/AlonaBot/internal/core/options"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/shared/componentresources"
)

type componentOptionSchemas struct {
	generation string
	config     *configschema.Schema
	adapter    *configschema.Schema
}

// OptionSchema 从组件本次资源或持久安装读取指定类别的配置 Schema。
func (a *Registry) OptionSchema(componentID string, kind coreoptions.SchemaTarget) (*configschema.Schema, bool) {
	// 1. 以当前 Active 为准查缓存，只返回与该代次相符的配置 Schema。
	ctx := context.Background()
	active, err := a.store.Component.Active(ctx, componentID)
	if err != nil || active == "" {
		return nil, false
	}

	current := a.schemaFor(componentID)
	var schema *configschema.Schema
	var filename string
	switch kind {
	case coreoptions.ConfigSchema:
		schema = current.config
		filename = "plugin_config_schema.json"
	case coreoptions.AdapterInstanceSchema:
		schema = current.adapter
		filename = "adapter_config_schema.json"
	default:
		return nil, false
	}
	if current.generation == active {
		return schema, schema != nil
	}

	// 2. 缓存代次不符时读取对应类别的声明。
	// Core 重启后停用组件没有 Session，从 Active 安装包或开发资源读取声明。
	in, err := a.store.Component.GetInstall(ctx, componentID)
	if err != nil || in.Uninstalled {
		return nil, false
	}
	var raw []byte
	if in.Source == component.DevelopmentSource {
		if entry, ok := a.Development(componentID); ok {
			raw = entry.Binding.Resources.ConfigSchema
			if kind == coreoptions.AdapterInstanceSchema {
				raw = entry.Binding.Resources.AdapterConfigSchema
			}
		}
	} else {
		directory, err := launch.InstalledDirectory(a.dir, in)
		if err != nil {
			return nil, false
		}
		raw, err = os.ReadFile(filepath.Join(directory, filename))
		if err != nil {
			return nil, false
		}
	}

	if len(raw) == 0 {
		return nil, false
	}
	schema, problems := configschema.Parse(raw)
	return schema, len(problems) == 0
}

// optionSchemas 解析配置资源，保留组件和 Adapter 实例各自的 Schema。
func optionSchemas(resources componentresources.Resources) (componentOptionSchemas, error) {
	var result componentOptionSchemas
	for _, entry := range []struct {
		name   string
		raw    []byte
		schema **configschema.Schema
	}{{"plugin_config_schema.json", resources.ConfigSchema, &result.config}, {"adapter_config_schema.json", resources.AdapterConfigSchema, &result.adapter}} {
		if entry.raw == nil {
			continue
		}
		schema, problems := configschema.Parse(entry.raw)
		if len(problems) != 0 {
			return result, fmt.Errorf("%s: %v", entry.name, problems)
		}
		*entry.schema = schema
	}
	return result, nil
}

// ProfileSchema 读取指定代次允许 Profile 覆盖的配置声明，保留读取和解析错误。
func (a *Registry) ProfileSchema(ctx context.Context, id, active string) (*configschema.Schema, error) {
	// 1. 代码配置保留完整取值；其余组件按指定代次读取声明。
	if active == "" || a.pluginConfigs[id] != nil {
		return nil, nil
	}
	schemas := a.schemaFor(id)
	if schemas.generation == active {
		return schemas.config, nil
	}

	// 2. 缓存未命中时，从开发资源或匹配安装记录的程序包读取配置 Schema。
	installed, err := a.store.Component.GetInstall(ctx, id)
	if err != nil {
		return nil, err
	}
	var raw []byte
	if installed.Source == component.DevelopmentSource {
		raw, _, err = a.DevelopmentConfig(id)
	} else {
		directory, directoryErr := launch.InstalledDirectory(a.dir, installed)
		if directoryErr != nil {
			return nil, directoryErr
		}
		raw, err = os.ReadFile(filepath.Join(directory, "plugin_config_schema.json"))
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
	}
	if err != nil {
		return nil, err
	}

	// 3. 缺少声明时返回 nil，有内容时返回解析结果或错误。
	if len(raw) == 0 {
		return nil, nil
	}
	schema, problems := configschema.Parse(raw)
	if len(problems) > 0 {
		return nil, fmt.Errorf("invalid active config schema for %s: %v", id, problems)
	}
	return schema, nil
}
