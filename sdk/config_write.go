package sdk

import (
	"context"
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

// ConfigUpdate builds a field-level configuration patch applied by [ConfigUpdate.Apply].
type ConfigUpdate struct {
	plugin   *Plugin
	presetID string
	ctx      context.Context
	ops      []configUpdateOp
	err      error
}

type configUpdateOp struct {
	path  string
	value any
	reset bool
}

// UpdateConfig starts a chained configuration update for the optional target.
//
//	err := p.UpdateConfig(c).Set("provider", "serper").Apply()
//	err := p.UpdateConfig(c).Reset("provider").Apply()
//	err := p.UpdateConfig().Set("auto_parse", false).Set("retry.max_attempts", 5).Apply()
//	err := p.UpdateConfig("news").Set("provider", "firecrawl").Apply()
//
// Pass no arguments, nil, "", or "default" to edit the base configuration.
// Pass a preset ID string to edit a specific preset. A [context.Context]
// targets the component's preset for the request and preserves deadlines,
// cancellation, and tracing. An unbound context targets the base configuration.
//
// For a named preset, Core writes global fields to the base configuration
// first, then applies fields marked "profile": true to the preset.
//
// Release locks needed by configuration callbacks before calling [ConfigUpdate.Apply].
// A pending edit, concurrent change, or restart requirement returns
// [errcode.FailedPrecondition]. A [config.SyncError] identifies the committed changes.
// See [Apply changes without restarting].
//
// [Apply changes without restarting]: https://alonabot.github.io/en/docs/tutorial/config#apply-changes-without-restarting
func (p *Plugin) UpdateConfig(target ...any) *ConfigUpdate {
	u := &ConfigUpdate{plugin: p}
	if len(target) == 0 {
		return u
	}
	if len(target) > 1 {
		u.err = errcode.InvalidArgument.New("UpdateConfig accepts at most one target (context.Context, string, or nil)")
		return u
	}
	switch v := target[0].(type) {
	case nil:
	case string:
		u.presetID = v
	case context.Context:
		u.ctx = v
	default:
		u.err = errcode.InvalidArgument.Errorf("UpdateConfig target must be context.Context, string, or nil; got %T", target[0])
	}
	return u
}

// Set schedules path to be updated to value when [ConfigUpdate.Apply] runs.
//
// path uses dotted keys for nested objects (for example, "retry.max_attempts").
// value may be a scalar, slice, map, or struct matching the schema field.
func (u *ConfigUpdate) Set(path string, value any) *ConfigUpdate {
	if u.err != nil {
		return u
	}
	if strings.TrimSpace(path) == "" {
		u.err = errcode.InvalidArgument.New("configuration field path must not be empty")
		return u
	}
	u.ops = append(u.ops, configUpdateOp{path: path, value: value})
	return u
}

// Reset schedules path to be cleared (JSON null) when [ConfigUpdate.Apply] runs.
//
// Resetting a preset override restores inheritance from the base configuration.
// Resetting a base field restores its schema default.
func (u *ConfigUpdate) Reset(path string) *ConfigUpdate {
	if u.err != nil {
		return u
	}
	if strings.TrimSpace(path) == "" {
		u.err = errcode.InvalidArgument.New("configuration field path must not be empty")
		return u
	}
	u.ops = append(u.ops, configUpdateOp{path: path, reset: true})
	return u
}

// Apply encodes and commits all queued [ConfigUpdate.Set] and [ConfigUpdate.Reset] operations.
func (u *ConfigUpdate) Apply() error {
	if u.err != nil {
		return u.err
	}
	if len(u.ops) == 0 {
		return errcode.InvalidArgument.New("at least one Set or Reset operation is required")
	}

	// 1. Use the owning launch even when several plugins run in one process.
	runtime := u.plugin.configSession.Load()
	if runtime == nil || !u.plugin.configMu.TryLock() {
		return errcode.FailedPrecondition.New("configuration update unavailable")
	}
	current := u.plugin.configState.Load()
	u.plugin.configMu.Unlock()
	if current == nil {
		return errcode.FailedPrecondition.New("configuration update unavailable")
	}
	session, err := registry.Ready(runtime.Ctx())
	if err != nil {
		return err
	}

	// 2. Validate template ownership against the target view at this revision.
	presetID := u.presetID
	if u.ctx != nil {
		if bound, ok := u.ctx.Value(profileContextKey{}).(profileContextValue); ok {
			presetID = bound.presetID
			if bound.plugin != u.plugin {
				presetID = current.presetFor(bound.profileID)
			}
		}
	}
	patch := make(map[string]any)
	fields := current.schema.Fields()
	base := registry.Config(current.base)
	if view, ok := current.values[presetID]; ok {
		base = registry.Config(view)
	}
	for _, op := range u.ops {
		if err := applyConfigOp(base, patch, fields, op); err != nil {
			return err
		}
	}
	raw, err := json.Marshal(patch)
	if err != nil {
		return errcode.InvalidArgument.Errorf("encode configuration: %v", err)
	}

	// 3. Core calls back into this plugin before replying. Keep configMu free.
	callCtx := runtime.Ctx()
	if u.ctx != nil {
		callCtx = u.ctx
	}
	request := &pb.ConfigPatchRequest{
		BaseRevision: current.revision,
		PatchJson:    raw,
		PresetId:     presetID,
	}
	response, err := registry.CallProtoOn[*pb.ConfigPatchRequest, *pb.ConfigPatchResponse](callCtx, session, wire.ServiceConfigPatch, request, true)
	if err != nil && response.GetRevision() != 0 {
		return &config.SyncError{Err: err, Revision: response.Revision, ChangedPaths: response.ChangedPaths}
	}
	return err
}

// applyConfigOp writes one Set or Reset operation into the merge-patch map.
func applyConfigOp(base registry.Config, out map[string]any, fields []*configschema.Field, op configUpdateOp) error {
	if op.reset || op.value == nil {
		return writeNullConfigField(out, fields, op.path)
	}
	v := reflect.ValueOf(op.value)
	if v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return writeNullConfigField(out, fields, op.path)
		}
		v = v.Elem()
	}
	return writeConfigField(base, out, fields, op.path, v, true)
}

// writeNullConfigField records a JSON null at a declared dotted field path.
func writeNullConfigField(out map[string]any, fields []*configschema.Field, path string) error {
	key, rest, nested := strings.Cut(path, ".")
	for _, field := range fields {
		if field.Name() != key {
			continue
		}
		if !nested {
			out[key] = nil
			return nil
		}
		if field.Type() != configschema.TypeObject {
			return errcode.InvalidArgument.Errorf("invalid configuration path %q", path)
		}
		child, err := ensureChildMap(out, key, path)
		if err != nil {
			return err
		}
		return writeNullConfigField(child, field.Items(), rest)
	}
	return errcode.InvalidArgument.Errorf("undeclared configuration field %q", path)
}

// ensureChildMap creates or reuses the nested object map at key, rejecting scalar/object conflicts.
func ensureChildMap(out map[string]any, key, fullPath string) (map[string]any, error) {
	existing, exists := out[key]
	if !exists {
		child := map[string]any{}
		out[key] = child
		return child, nil
	}
	child, ok := existing.(map[string]any)
	if !ok {
		return nil, errcode.InvalidArgument.Errorf("conflicting configuration path %q", fullPath)
	}
	return child, nil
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
		if err := writeConfigField(base, out, fields, path, v.Field(i), false); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// writeConfigField shares the parent object of paths such as server.host and server.port.
func writeConfigField(base registry.Config, out map[string]any, fields []*configschema.Field, path string, v reflect.Value, allowOverwrite bool) error {
	key, rest, nested := strings.Cut(path, ".")
	for _, field := range fields {
		if field.Name() != key {
			continue
		}
		if !nested {
			if _, exists := out[key]; exists && !allowOverwrite {
				return errcode.InvalidArgument.Errorf("duplicate configuration field %q", path)
			}
			item, err := configValue(base, field, v)
			if err != nil {
				return err
			}
			out[key] = item
			return nil
		}
		if field.Type() != configschema.TypeObject {
			return errcode.InvalidArgument.Errorf("invalid configuration path %q", path)
		}
		child, err := ensureChildMap(out, key, path)
		if err != nil {
			return err
		}
		return writeConfigField(base, child, field.Items(), rest, v, allowOverwrite)
	}
	return errcode.InvalidArgument.Errorf("undeclared configuration field %q", path)
}

// configValue restores the schema representation of values converted by Bind.
func configValue(base registry.Config, field *configschema.Field, v reflect.Value) (any, error) {
	if v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return nil, nil
		}
		v = v.Elem()
	}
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
