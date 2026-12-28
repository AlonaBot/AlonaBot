package sdk

import (
	"encoding/json"
	"reflect"
	"strings"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"github.com/AlonaBot/AlonaBot/sdk/config"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
)

// UpdateConfig saves the supplied fields of this plugin's base configuration.
//
//	var settings struct { AutoParse bool }
//	if err := p.Config().Bind(&settings); err != nil { return err }
//	settings.AutoParse = false
//	return p.UpdateConfig(settings)
//
// Pass a struct, a pointer to it or a JSON object map. Struct fields follow
// [config.Config.Bind] naming rules, including zero values. Use a small struct
// for individual edits: every supplied field replaces its value as of this call.
// Lists replace all rows. Bind from [Plugin.Config] to avoid saving Profile overrides.
//
// The plugin Session owns the call. Release locks needed by configuration callbacks
// before calling. A pending edit, concurrent change or restart requirement returns
// [errcode.FailedPrecondition]. A [config.SyncError] means the update took effect.
// See [Apply changes without restarting].
//
// [Apply changes without restarting]: https://alonabot.github.io/en/docs/tutorial/config#apply-changes-without-restarting
func (p *Plugin) UpdateConfig(cfg any) error {
	// 1. Use the owning launch even when several plugins run in one process.
	runtime := p.configSession.Load()
	if runtime == nil || !p.configMu.TryLock() {
		return errcode.FailedPrecondition.New("configuration update unavailable")
	}
	current := p.configState.Load()
	p.configMu.Unlock()
	session, err := registry.Ready(runtime.Ctx())
	if err != nil {
		return err
	}

	// 2. Encode against the same base revision sent to Core.
	value := reflect.Indirect(reflect.ValueOf(cfg))
	if value.Kind() != reflect.Struct && (value.Kind() != reflect.Map || value.IsNil() || value.Type().Key().Kind() != reflect.String) {
		return errcode.InvalidArgument.New("expected a configuration object")
	}
	patch, err := configObject(registry.Config(current.base), current.schema.Fields(), value)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(patch)
	if err != nil {
		return errcode.InvalidArgument.Errorf("encode configuration: %v", err)
	}

	// 3. Core calls back into this plugin before replying. Keep configMu free.
	request := &pb.ConfigPatchRequest{BaseRevision: current.revision, PatchJson: raw}
	response, err := registry.CallProtoOn[*pb.ConfigPatchRequest, *pb.ConfigPatchResponse](runtime.Ctx(), session, wire.ServiceConfigPatch, request, true)
	if err != nil && response.GetRevision() != 0 {
		return &config.SyncError{Err: err}
	}
	return err
}

// configObject expands dotted binding paths before Core applies the merge patch.
func configObject(base registry.Config, fields []*configschema.Field, v reflect.Value) (any, error) {
	if v.Kind() == reflect.Map {
		return v.Interface(), nil
	}
	if v.Type() == reflect.TypeFor[config.Config]() {
		return nil, errcode.InvalidArgument.New("bind configuration objects to structs before saving")
	}
	out := make(map[string]any)
	for i := range v.NumField() {
		f := v.Type().Field(i)
		if !f.IsExported() {
			continue
		}
		path := registry.ConfigFieldPath(f)
		if path == "-" {
			continue
		}
		if err := writeConfigField(base, out, fields, path, v.Field(i)); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// writeConfigField shares the parent object of paths such as server.host and server.port.
func writeConfigField(base registry.Config, out map[string]any, fields []*configschema.Field, path string, v reflect.Value) error {
	key, rest, nested := strings.Cut(path, ".")
	for _, field := range fields {
		if field.Name() != key {
			continue
		}
		if !nested {
			if _, exists := out[key]; exists {
				return errcode.InvalidArgument.Errorf("duplicate configuration field %q", path)
			}
			item, err := configValue(base, field, v)
			if err != nil {
				return err
			}
			out[key] = item
			return nil
		}
		if _, exists := out[key]; !exists {
			out[key] = map[string]any{}
		}
		child, ok := out[key].(map[string]any)
		if !ok || field.Type() != configschema.TypeObject {
			return errcode.InvalidArgument.Errorf("invalid configuration path %q", path)
		}
		return writeConfigField(base, child, field.Items(), rest, v)
	}
	return errcode.InvalidArgument.Errorf("undeclared configuration field %q", path)
}

// configValue restores the schema representation of values converted by Bind.
func configValue(base registry.Config, field *configschema.Field, v reflect.Value) (any, error) {
	switch x := v.Interface().(type) {
	case config.Template:
		return base.TemplateValue(registry.ConfigTemplate{Config: registry.Config(x.Config)})
	case time.Time:
		if x.IsZero() {
			return "", nil
		}
		if field.Type() == configschema.TypeDate {
			return x.Format(time.DateOnly), nil
		}
	case time.Duration:
		if x < 0 || x >= 24*time.Hour || x%time.Minute != 0 {
			return nil, errcode.InvalidArgument.Errorf("invalid time of day for %q", field.Name())
		}
		return time.Time{}.Add(x).Format("15:04"), nil
	default:
		if v.Kind() == reflect.Struct {
			return configObject(base, field.Items(), v)
		}
		if v.Kind() == reflect.Slice && v.Type().Elem().Kind() == reflect.Struct {
			rows := make([]any, v.Len())
			for i := range rows {
				item, err := configValue(base, field, v.Index(i))
				if err != nil {
					return nil, err
				}
				rows[i] = item
			}
			return rows, nil
		}
	}
	return v.Interface(), nil
}
