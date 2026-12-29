package state

import (
	"database/sql"
	_ "embed"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"github.com/AlonaBot/AlonaBot/internal/core/state/profile"
)

//go:embed sql/state_layout_fixture.sql
var previousLayoutRows string

//go:embed sql/plugin_presets_fixture.sql
var previousPresetRows string

// previousLayout 从已发布的建表脚本创建旧库，转换前的业务记录由对应版本的 fixture 提供。
func previousLayout(t *testing.T, rows string, extra ...string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, database.StateFile)
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	}()

	scripts := []string{"0001_initial.sql", "0002_command_menu.sql", "0003_profile_session_access.sql", "0004_config_revision.sql", "0005_v0.6.0.sql", "0005_v0.6.0_finish.sql"}
	for _, name := range append(scripts, extra...) {
		raw, err := os.ReadFile(filepath.Join("migration", "migrations", name))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.ExecContext(t.Context(), string(raw)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.ExecContext(t.Context(), rows); err != nil {
		t.Fatal(err)
	}
	return dir
}

// TestPluginPresetUpgrade 验证版本 7 的覆盖按组件独立迁移，重开后仍保留原始值和开关。
func TestPluginPresetUpgrade(t *testing.T) {
	ctx := t.Context()
	dir := previousLayout(t, previousPresetRows, "0006_state_layout.sql", "0006_state_layout_finish.sql", "0007_model_usage.sql")
	if err := mustOpen(t, dir).Close(); err != nil {
		t.Fatal(err)
	}
	s := mustOpen(t, dir)
	snapshot, err := s.Profile.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Presets) != 2 || len(snapshot.PresetOverrides) != 3 || len(snapshot.Plugins) != 3 || s.db.Migrator().HasTable("profile_override") {
		t.Fatalf("upgraded profile snapshot = %+v", snapshot)
	}
	for _, preset := range snapshot.Presets {
		if preset.ID != "news" || preset.Name != "新闻" || preset.Sequence != 1 {
			t.Fatalf("migrated preset = %+v", preset)
		}
	}
	for _, row := range snapshot.Plugins {
		if row.Enabled != (row.PluginID == "other") || (row.ProfileID == "news" && row.PresetID != "news") || (row.ProfileID == "quiet" && row.PresetID != "") {
			t.Fatalf("migrated binding = %+v", row)
		}
	}
	values := map[string]string{}
	for _, row := range snapshot.PresetOverrides {
		values[row.PluginID+"/"+row.Path] = row.Value
	}
	if values["demo/mode"] != `"fast"` || values["other/mode"] != `"slow"` || values["demo/old"] != `{ "id": 9007199254740993 }` {
		t.Fatalf("migrated fields = %v", values)
	}
}

// TestStateLayoutUpgrade 经真实 SQLite 打开、升级与重开，验证配置、Profile、权限和其他持久记录保留。
func TestStateLayoutUpgrade(t *testing.T) {
	ctx, dir := t.Context(), previousLayout(t, previousLayoutRows)
	s := mustOpen(t, dir)
	current, err := s.Component.CurrentConfig(ctx, "demo")
	want := component.ConfigRevision{PluginID: "demo", Revision: 2, ConfigJSON: `{"value":"hot"}`, SecretPaths: `["token"]`, Corrections: `[{"path":"value"}]`}
	if err != nil || current != want {
		t.Fatalf("active configuration = %+v, %v", current, err)
	}
	if initial, err := s.Component.GenerationConfig(ctx, "g1"); err != nil || initial != `{"value":"initial"}` {
		t.Fatalf("initial configuration = %s, %v", initial, err)
	}
	if effective, err := s.Component.EffectiveGenerationConfig(ctx, "g1"); err != nil || effective != want.ConfigJSON {
		t.Fatalf("effective configuration = %s, %v", effective, err)
	}
	pending, err := s.Component.GetPendingConfig(ctx, "demo")
	if err != nil || pending.BaseRevision != 2 || pending.ConfigJSON != `{"value":"pending"}` {
		t.Fatalf("pending configuration = %+v, %v", pending, err)
	}
	operation, err := s.Component.ConfigOperation(ctx, "demo", "op")
	if err != nil || operation.State != "unknown" || operation.ConfigJSON != `{"value":"candidate"}` || operation.ErrorMessage != "ack lost" {
		t.Fatalf("configuration operation = %+v, %v", operation, err)
	}

	// 1. 复制 Profile 保留原始 JSON、访问顺序与空 allow 名单，会话指定仍归来源。
	if err := s.Profile.Create(ctx, profile.Profile{ID: "copy", Name: "副本"}, "custom", nil); err != nil {
		t.Fatal(err)
	}
	snapshot, err := s.Profile.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range snapshot.Profiles {
		if row.ID == "custom" || row.ID == "copy" {
			if row.PlatformSettings != `{ "reply": {"prefix": null}, "command_prefixes": ["!"] }` {
				t.Fatalf("platform settings = %s", row.PlatformSettings)
			}
		}
	}
	access, err := s.Profile.SessionAccess(ctx, "copy")
	wantSessions := []profile.Session{{Instance: "bot", Session: "bot:group:2"}, {Instance: "bot", Session: "bot:group:1"}}
	if err != nil || access.Mode != "allow" || !reflect.DeepEqual(access.Sessions, wantSessions) {
		t.Fatalf("copied session access = %+v, %v", access, err)
	}
	empty, err := s.Profile.SessionAccess(ctx, "empty")
	if err != nil || empty.Mode != "allow" || len(empty.Sessions) != 0 {
		t.Fatalf("empty allow list = %+v, %v", empty, err)
	}
	defaults, err := s.Profile.SessionAccess(ctx, "default")
	if err != nil || defaults.Mode != "all" || len(defaults.Sessions) != 0 {
		t.Fatalf("default access = %+v, %v", defaults, err)
	}
	if len(snapshot.Assignments) != 1 || snapshot.Assignments[0].ProfileID != "custom" {
		t.Fatalf("assignments = %+v", snapshot.Assignments)
	}
	// 旧 profile_override 非空覆盖自动迁入命名配置方案，并回填 profile_plugin.preset_id；复制配置文件共用同一方案。
	if len(snapshot.Presets) != 1 || snapshot.Presets[0].PluginID != "demo" || snapshot.Presets[0].Name != "自定义" {
		t.Fatalf("migrated presets = %+v", snapshot.Presets)
	}
	migratedPresetID := snapshot.Presets[0].ID
	if len(snapshot.PresetOverrides) != 1 || snapshot.PresetOverrides[0].PresetID != migratedPresetID || snapshot.PresetOverrides[0].Path != "value" || snapshot.PresetOverrides[0].Value != `"override"` {
		t.Fatalf("migrated preset overrides = %+v", snapshot.PresetOverrides)
	}
	var boundCustom, boundCopy string
	for _, row := range snapshot.Plugins {
		if row.ProfileID == "custom" && row.PluginID == "demo" {
			boundCustom = row.PresetID
		}
		if row.ProfileID == "copy" && row.PluginID == "demo" {
			boundCopy = row.PresetID
		}
	}
	if boundCustom != migratedPresetID || boundCopy != migratedPresetID {
		t.Fatalf("bound preset ids = custom:%q copy:%q, want %q", boundCustom, boundCopy, migratedPresetID)
	}

	// 2. 权限模式独立于启用标记；保留全部、指定与空名单三种含义。
	all, instances, err := s.Component.AdapterInstanceAccess(ctx, "demo")
	if err != nil || all || !reflect.DeepEqual(instances, []string{"bot"}) {
		t.Fatalf("restricted access = %v, %v, %v", all, instances, err)
	}
	if err := s.Component.SetEnabled(ctx, "demo", false); err != nil {
		t.Fatal(err)
	}
	if allowed, err := s.Component.AdapterInstanceAllowed(ctx, "demo", "elsewhere"); err != nil || allowed {
		t.Fatalf("access after disable = %v, %v", allowed, err)
	}
	if all, _, err := s.Component.AdapterInstanceAccess(ctx, "other"); err != nil || !all {
		t.Fatalf("unrestricted access = %v, %v", all, err)
	}
	if err := s.Component.SetAdapterInstanceAccess(ctx, "demo", false, nil); err != nil {
		t.Fatal(err)
	}
	if all, instances, err := s.Component.AdapterInstanceAccess(ctx, "demo"); err != nil || all || len(instances) != 0 {
		t.Fatalf("empty instance allow list = %v, %v, %v", all, instances, err)
	}

	// 3. 升级与全新建库结构一致，旧表消失且其他业务记录和重开结果保留。
	for _, table := range []string{"config_revision", "profile_platform", "profile_session_access", "plugin_adapter_restriction", "profile_override"} {
		if s.db.Migrator().HasTable(table) {
			t.Fatalf("previous table remains: %s", table)
		}
	}
	for _, table := range []string{"plugin_runtime", "command_policy", "tool_policy", "secret", "generation_secret_path", "conversation_entry", "adapter_cursor", "scheduled_job", "dynamic_task"} {
		var count int64
		if err := s.db.Table(table).Count(&count).Error; err != nil || count != 1 {
			t.Fatalf("preserved %s count = %d, %v", table, count, err)
		}
	}
	var upgraded, fresh []struct{ Name, SQL string }
	query := "SELECT name, sql FROM sqlite_master WHERE type IN ('table','index') AND name NOT LIKE 'sqlite_%' ORDER BY name"
	if err := s.db.Raw(query).Scan(&upgraded).Error; err != nil {
		t.Fatal(err)
	}
	clean := mustOpen(t, t.TempDir())
	if err := clean.db.Raw(query).Scan(&fresh).Error; err != nil || !reflect.DeepEqual(upgraded, fresh) {
		t.Fatalf("fresh and upgraded schemas differ: %v", err)
	}
	tables, err := s.db.Migrator().GetTables()
	if err != nil || len(tables) != 36 {
		t.Fatalf("tables = %v, %v", tables, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := mustOpen(t, dir)
	if got, err := reopened.Component.CurrentConfig(ctx, "demo"); err != nil || got != want {
		t.Fatalf("reopened configuration = %+v, %v", got, err)
	}
}
