package profile

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
)

// newPresetService 为每个用例建立独立的状态库和可覆盖的组件声明。
func newPresetService(t *testing.T) *Service {
	t.Helper()
	ctx := t.Context()
	store, err := state.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	if err := store.Component.AddInstall(ctx, component.Install{
		Role: component.RolePlugin, PluginID: "websearch", Source: "local", Entrypoint: "bin/websearch", BuildDigest: []byte{1},
	}); err != nil {
		t.Fatal(err)
	}
	schema, problems := configschema.Parse([]byte(`{"provider":{"type":"string","default":"tavily","profile":true},"timeout":{"type":"int","default":10}}`))
	if len(problems) > 0 {
		t.Fatalf("parse schema problems: %+v", problems)
	}
	svc, err := New(ctx, Options{
		Store: store,
		Schema: func(context.Context, string) (*configschema.Schema, error) {
			return schema, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	return svc
}

// TestPluginPatchRollback 验证方案创建或共享后超出下发预算时，开关、绑定与字段一起回滚。
func TestPluginPatchRollback(t *testing.T) {
	ctx, svc := t.Context(), newPresetService(t)
	const pluginID = "websearch"
	first, err := svc.Create(ctx, "甲", "", "")
	if err != nil {
		t.Fatal(err)
	}
	second, err := svc.Create(ctx, "乙", "", "")
	if err != nil {
		t.Fatal(err)
	}
	disabled := false
	reject := func(presetID *string, size int) {
		t.Helper()
		value, err := json.Marshal(strings.Repeat("x", size))
		if err != nil {
			t.Fatal(err)
		}
		err = svc.PatchPlugin(ctx, second.ID, pluginID, PluginPatch{Enabled: &disabled, PresetID: presetID, Overrides: map[string]json.RawMessage{"provider": value}})
		var detail *validate.Error
		if !errors.As(err, &detail) || detail.Code != pb.ErrorCode_ERROR_CODE_RESOURCE_EXHAUSTED {
			t.Fatalf("expected frame limit, got %v", err)
		}
		if err := svc.refresh(ctx); err != nil {
			t.Fatal(err)
		}
		if !svc.PluginEnabled(second.ID, pluginID) || svc.PluginPresetID(second.ID, pluginID) != "" {
			t.Fatal("failed patch changed plugin settings")
		}
	}

	// 1. 首次直接写入会创建方案，失败后库中应无方案和绑定。
	reject(nil, wire.MaxFrame)
	if len(svc.snapshot.Presets) != 0 || len(svc.snapshot.Plugins) != 0 || len(svc.snapshot.PresetOverrides) != 0 {
		t.Fatal("failed patch left preset records")
	}

	// 2. 单份覆盖可以下发，两个配置文件共享后超过预算，原有方案仍保留旧值。
	if err := svc.PatchPlugin(ctx, first.ID, pluginID, PluginPatch{Overrides: map[string]json.RawMessage{"provider": json.RawMessage(`"old"`)}}); err != nil {
		t.Fatal(err)
	}
	presetID := svc.PluginPresetID(first.ID, pluginID)
	reject(&presetID, wire.MaxFrame/2)
	if svc.PluginPresetID(first.ID, pluginID) != presetID || string(svc.Overrides(pluginID)[presetID]["provider"]) != `"old"` {
		t.Fatal("failed patch changed the shared preset")
	}
}

// TestPresetLifecycleAndSharing 验证配置方案的创建、复制、多配置文件共用、编辑、清理与删除回退。
func TestPresetLifecycleAndSharing(t *testing.T) {
	ctx, svc := t.Context(), newPresetService(t)

	// 1. 新建两个顶层配置文件，默认均使用空方案 ID（跟随默认），不自动派生插件配置方案。
	p1, err := svc.Create(ctx, "前端群", "teal", "")
	if err != nil {
		t.Fatal(err)
	}
	p2, err := svc.Create(ctx, "后端群", "navy", "")
	if err != nil {
		t.Fatal(err)
	}
	if list, err := svc.Presets("websearch"); err != nil || len(list) != 0 {
		t.Fatalf("initial presets = %+v, %v; want empty", list, err)
	}

	// 2. 创建独立方案并让两个配置文件共同选用。
	fast, err := svc.CreatePreset(ctx, "websearch", "新闻高速", "", map[string]json.RawMessage{
		"provider": json.RawMessage(`"serper"`),
	})
	if err != nil {
		t.Fatal(err)
	}
	fastID := fast.ID
	if err := svc.PatchPlugin(ctx, p1.ID, "websearch", PluginPatch{PresetID: &fastID}); err != nil {
		t.Fatal(err)
	}
	if err := svc.PatchPlugin(ctx, p2.ID, "websearch", PluginPatch{PresetID: &fastID}); err != nil {
		t.Fatal(err)
	}

	// 3. 验证纯绑定关系、方案级 profile_ids 引用、全量方案列表与复制方案。
	pluginsP1, err := svc.Plugins(p1.ID)
	if err != nil || len(pluginsP1) != 1 {
		t.Fatalf("plugins p1 = %+v, %v", pluginsP1, err)
	}
	if pluginsP1[0].PresetID != fastID || !pluginsP1[0].Enabled {
		t.Fatalf("unexpected plugin binding: %+v", pluginsP1[0])
	}
	fastPreset, err := svc.PresetByID("websearch", fastID)
	if err != nil || fastPreset.Name != "新闻高速" || len(fastPreset.ProfileIDs) != 2 || string(fastPreset.Overrides["provider"]) != `"serper"` {
		t.Fatalf("unexpected preset projection: %+v, %v", fastPreset, err)
	}
	if all := svc.AllPresets(); len(all) != 1 || all[0].ID != fastID {
		t.Fatalf("all presets = %+v, want [%s]", all, fastID)
	}
	overridesByPreset := svc.Overrides("websearch")
	if len(overridesByPreset) != 1 || string(overridesByPreset[fastID]["provider"]) != `"serper"` {
		t.Fatalf("overrides by preset = %+v", overridesByPreset)
	}
	copied, err := svc.CreatePreset(ctx, "websearch", "副本方案", fastID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := svc.PresetByID("websearch", copied.ID); err != nil || string(got.Overrides["provider"]) != `"serper"` {
		t.Fatalf("copied preset = %+v, %v", got, err)
	}

	// 4. 更新共享方案后从方案视图可见最新值，删除字段覆盖恢复跟随默认。
	newName := "深度检索"
	if err := svc.UpdatePreset(ctx, "websearch", fastID, PresetPatch{
		Name:      &newName,
		Overrides: map[string]json.RawMessage{"provider": json.RawMessage(`"exa"`)},
	}); err != nil {
		t.Fatal(err)
	}
	updatedFast, err := svc.PresetByID("websearch", fastID)
	if err != nil || updatedFast.Name != "深度检索" || string(updatedFast.Overrides["provider"]) != `"exa"` {
		t.Fatalf("shared preset update not reflected: %+v, %v", updatedFast, err)
	}
	if err := svc.UpdatePreset(ctx, "websearch", fastID, PresetPatch{
		Overrides: map[string]json.RawMessage{"provider": json.RawMessage(`null`)},
	}); err != nil {
		t.Fatal(err)
	}
	if got := svc.Overrides("websearch"); len(got[fastID]) != 0 {
		t.Fatalf("null override did not delete key: %+v", got[fastID])
	}

	// 5. 删除正被两个配置文件引用的方案后，两个配置文件均自动回退到默认（preset_id == ""）。
	if err := svc.DeletePreset(ctx, "websearch", fastID); err != nil {
		t.Fatal(err)
	}
	if svc.PluginPresetID(p1.ID, "websearch") != "" || svc.PluginPresetID(p2.ID, "websearch") != "" {
		t.Fatalf("profiles did not fallback to default: p1=%q p2=%q", svc.PluginPresetID(p1.ID, "websearch"), svc.PluginPresetID(p2.ID, "websearch"))
	}
	list, err := svc.Presets("websearch")
	if err != nil || len(list) != 1 || list[0].ID != copied.ID {
		t.Fatalf("remaining presets = %+v, %v", list, err)
	}
}
