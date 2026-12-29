package profile

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
)

// Reader 绑定运行期的配置文件读取入口，每次操作重新读取适用的快照。
type Reader struct {
	Store      *state.Store
	Settings   *settings.File
	SchemaAt   func(ctx context.Context, componentID, generationID string) (*configschema.Schema, error)
	CodeConfig func(componentID string) json.RawMessage // nil 或空值时读取持久快照。
}

// NewScoped 读取一次配置文件快照，仅将传入的 Schema 应用于指定组件。
// 传入 nil Schema 时仍读取完整快照，各组件均无有效覆盖。
func NewScoped(ctx context.Context, store *state.Store, file *settings.File, componentID string, schema *configschema.Schema) (*Service, error) {
	return New(ctx, Options{Store: store, Settings: file, Schema: func(_ context.Context, id string) (*configschema.Schema, error) {
		if id == componentID {
			return schema, nil
		}
		return nil, nil
	}})
}

// ReadActiveSchema 读取 Active 代次的 Schema；没有 Active 时返回 nil，不调用 read。
func ReadActiveSchema(ctx context.Context, store *component.Store, componentID string, read func(context.Context, string, string) (*configschema.Schema, error)) (*configschema.Schema, error) {
	active, err := store.Active(ctx, componentID)
	if err != nil || active == "" {
		return nil, err
	}
	return read(ctx, componentID, active)
}

// targetProfile 按目标实例和会话查找 Profile，没有会话时只按实例解析。
func targetProfile(profiles *Service, target *pb.Target) Profile {
	if target.GetChatId() == "" {
		return profiles.Resolve(target.GetAdapterInstanceId(), "")
	}
	return profiles.Resolve(target.GetAdapterInstanceId(), TargetSession(target))
}

// ToolProfile 为工具调用读取目标 Profile 及其策略视图。
func (r Reader) ToolProfile(ctx context.Context, target *pb.Target) (*Service, string, error) {
	profiles, err := NewScoped(ctx, r.Store, r.Settings, "", nil)
	if err != nil {
		return nil, "", err
	}
	return profiles, targetProfile(profiles, target).ID, nil
}

// Resolve 返回目标配置文件的 ID 和当前组件在该配置文件下的启用状态。
func (r Reader) Resolve(ctx context.Context, id string, target *pb.Target) (string, bool, error) {
	view, err := r.profileView(ctx, id, target)
	return view.ProfileID, view.Enabled, err
}

// ResolveWithPreset 返回目标配置文件 ID、该组件绑定的配置方案 ID 及启用状态。
func (r Reader) ResolveWithPreset(ctx context.Context, id string, target *pb.Target) (profileID, presetID string, enabled bool, err error) {
	view, err := r.profileView(ctx, id, target)
	return view.ProfileID, view.PresetID, view.Enabled, err
}

// PresetForProfile 查询指定配置文件为目标组件绑定的配置方案 ID；默认方案返回空串。
func (r Reader) PresetForProfile(ctx context.Context, pluginID, profileID string) (string, error) {
	if r.Store == nil {
		return "", nil
	}
	if profileID == "" {
		profileID = Default
	}
	profiles, err := NewScoped(ctx, r.Store, r.Settings, "", nil)
	if err != nil {
		return "", err
	}
	return profiles.PluginPresetID(profileID, pluginID), nil
}

// profileView 在准入与过滤共用的 context 中冻结选择、开关、Active 和有效覆盖。
func (r Reader) profileView(ctx context.Context, id string, target *pb.Target) (View, error) {
	return ReadView(ctx, func() (View, error) {
		// 1. 固定 Active 代次及其声明，使后续开关和覆盖共用一次选择。
		active, err := r.Store.Component.Active(ctx, id)
		if err != nil {
			return View{}, err
		}
		if active == "" {
			return View{}, fmt.Errorf("plugin %s has no active generation", id)
		}
		schema, err := r.SchemaAt(ctx, id, active)
		if err != nil {
			return View{}, err
		}

		// 2. 用本次快照选择配置文件，缺省保留启用。
		profiles, err := NewScoped(ctx, r.Store, r.Settings, id, schema)
		if err != nil {
			return View{}, err
		}
		selected := targetProfile(profiles, target)
		presetID := profiles.PluginPresetID(selected.ID, id)
		view := View{ProfileID: selected.ID, PresetID: presetID, Enabled: profiles.PluginEnabled(selected.ID, id)}

		// 3. 以同一代次的有效配置为基础合并该组件所选方案的覆盖，供消息匹配使用。
		if r.CodeConfig != nil {
			view.Config = r.CodeConfig(id)
		}
		if view.Config == nil {
			raw, err := r.Store.Component.EffectiveGenerationConfig(ctx, active)
			if err != nil {
				return View{}, fmt.Errorf("read active generation config: %w", err)
			}
			view.Config = json.RawMessage(raw)
		}
		if presetID != "" {
			if overrides := profiles.Overrides(id)[presetID]; len(overrides) > 0 {
				view.Config, err = schema.ApplyProfile(view.Config, overrides)
				if err != nil {
					return View{}, err
				}
			}
		}
		return view, nil
	})
}

// ReadOverridesJSON 按传入的 Schema 读取并编码组件的有效覆盖。Schema 为 nil 时返回空 JSON 对象。
func ReadOverridesJSON(ctx context.Context, store *state.Store, file *settings.File, id string, schema *configschema.Schema) ([]byte, error) {
	profiles, err := NewScoped(ctx, store, file, id, schema)
	if err != nil {
		return nil, err
	}

	return json.Marshal(profiles.Overrides(id))
}

// BootstrapProfiles 将组件在各 Profile 下的有效配置覆盖项写入 boot.ProfileOverridesJson。
// boot 必须非 nil；其余字段保持原值，返回错误时 boot 保持不变。
// 组件由代码配置或 schema 为 nil 时写入空 JSON 对象（"{}"）。
func (r Reader) BootstrapProfiles(ctx context.Context, id string, schema *configschema.Schema, boot *pb.Bootstrap) error {
	// 1. 按传入的 Schema 筛选 Profile 快照中的有效覆盖项，编码为 SDK 接收的 JSON。
	// 待激活的代次也能按自己的声明筛选。
	if r.CodeConfig != nil && r.CodeConfig(id) != nil {
		schema = nil
	}
	raw, err := ReadOverridesJSON(ctx, r.Store, r.Settings, id, schema)
	if err != nil {
		return err
	}

	// 2. 全部准备成功后再写回目标字段。
	boot.ProfileOverridesJson = string(raw)
	return nil
}

// PlatformSettings 从同一份目标 Profile 快照读取命令前缀和回复设置。
func (r Reader) PlatformSettings(ctx context.Context, target *pb.Target) ([]string, settings.Reply, error) {
	profiles, err := NewScoped(ctx, r.Store, r.Settings, "", nil)
	if err != nil {
		return nil, settings.Reply{}, err
	}
	return profiles.EffectivePlatform(targetProfile(profiles, target).ID)
}

// ReplySettings 读取目标 Profile 生效的回复设置。
func (r Reader) ReplySettings(ctx context.Context, target *pb.Target) (settings.Reply, error) {
	_, reply, err := r.PlatformSettings(ctx, target)
	return reply, err
}

// MessageConfig 返回 Active 基础配置合并会话有效覆盖后的消息匹配视图。
func (r Reader) MessageConfig(ctx context.Context, pluginID string, event *pb.Event) (json.RawMessage, error) {
	view, err := r.profileView(ctx, pluginID, event.GetTarget())
	return view.Config, err
}
