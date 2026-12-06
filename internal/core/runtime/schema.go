package runtime

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	"github.com/AlonaBot/AlonaBot/internal/componentresources"
	coreoptions "github.com/AlonaBot/AlonaBot/internal/core/options"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
)

type componentOptionSchemas struct {
	generation string
	config     *configschema.Schema
	adapter    *configschema.Schema
}

// OptionSchema 从组件本次资源或持久安装读取指定类别的配置 Schema。
func (a *Runtime) OptionSchema(componentID string, kind coreoptions.SchemaKind) (*configschema.Schema, bool) {
	ctx := context.Background()
	active, err := a.store.Active(ctx, componentID)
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
	// Core 重启后停用组件没有 Session，从 Active 安装包或开发资源读取声明。
	in, err := a.store.GetInstall(ctx, componentID)
	if err != nil || in.Uninstalled {
		return nil, false
	}
	var raw []byte
	if in.Source == state.DevelopmentSource {
		if entry, ok := a.Development(componentID); ok {
			raw = entry.Binding.Resources.ConfigSchema
			if kind == coreoptions.AdapterInstanceSchema {
				raw = entry.Binding.Resources.AdapterConfigSchema
			}
		}
	} else {
		directory, err := InstalledDirectory(a.dir, in)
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
		if len(entry.raw) == 0 {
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

// ProfileSchema 读取指定代次的配置声明，保留读取和解析错误。
func (a *Runtime) ProfileSchema(ctx context.Context, id, active string) (*configschema.Schema, error) {
	if active == "" {
		return nil, nil
	}
	schemas := a.schemaFor(id)
	if schemas.generation == active {
		return schemas.config, nil
	}
	installed, err := a.store.GetInstall(ctx, id)
	if err != nil {
		return nil, err
	}
	var raw []byte
	if installed.Source == state.DevelopmentSource {
		raw, _, err = a.DevelopmentConfig(id)
	} else {
		directory, directoryErr := InstalledDirectory(a.dir, installed)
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
	if len(raw) == 0 {
		return nil, nil
	}
	schema, problems := configschema.Parse(raw)
	if len(problems) > 0 {
		return nil, fmt.Errorf("invalid active config schema for %s: %v", id, problems)
	}
	return schema, nil
}
