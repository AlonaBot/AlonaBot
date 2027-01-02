package component_test

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	components "github.com/AlonaBot/AlonaBot/internal/core/component"
	"github.com/AlonaBot/AlonaBot/internal/core/component/catalog"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
)

// TestSkillRevisionAccess 用实际安装记录验证审批期间换版、停用或卸载会使旧请求失效。
func TestSkillRevisionAccess(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	store, err := state.Open(ctx, dir)
	check(err)
	defer func() { check(store.Close()) }()
	reader := &catalog.Reader{Records: store.Component, PackageDir: filepath.Join(dir, "packages")}
	inventory := components.Inventory{Catalog: reader}
	const id = "alonabot-plugin-recap"
	in := component.Install{PluginID: id, Role: component.RolePlugin, Version: "1.0.0", BuildDigest: make([]byte, 32), Source: "github.com/example/recap", Entrypoint: "component"}
	check(store.Component.AddInstall(ctx, in))
	check(store.Component.SetEnabled(ctx, id, true))
	publish := func(version string) {
		in.Version = version
		root := reader.Directory(in)
		base := filepath.Join(root, "skills", "recap")
		check(os.MkdirAll(base, 0700))
		raw := fmt.Sprintf("manifest_version: 1\nname: Recap\nid: %s\nversion: %s\nprotocol_min_major: 3\nprotocol_max_major: 3\nrequired_capabilities: []\nos: linux\narch: amd64\nentrypoint: component\nsource: github.com/example/recap\nmigration_mode: none\nprepare_effects: none\n", id, version)
		check(os.WriteFile(filepath.Join(root, "plugin.yaml"), []byte(raw), 0600))
		check(os.WriteFile(filepath.Join(base, "SKILL.md"), []byte(version), 0600))
		check(os.WriteFile(filepath.Join(base, "guide"), []byte(version), 0700))
		check(store.Component.ReplaceProgram(ctx, id, version, in.Entrypoint, "", in.BuildDigest))
	}
	allowed := func(profile, plugin string) bool { return profile == "work" && plugin == id }
	publish("1.0.0")
	q := &pb.ComponentSkillsRequest{Profile: "work"}
	list, err := inventory.Skills(ctx, q, allowed)
	check(err)
	if len(list.Skills) != 1 || len(list.Skills[0].Files) != 0 {
		t.Fatalf("catalog: %v", list)
	}
	q.Component, q.Directory, q.Revision = id, "recap", list.Skills[0].Revision
	verify := func(available bool) {
		t.Helper()
		got, err := inventory.Skills(ctx, q, allowed)
		if !available {
			if err == nil {
				t.Fatal("stale request succeeded")
			}
			return
		}
		check(err)
		if string(got.Skills[0].Files["guide"]) != "1.0.0" {
			t.Fatalf("wrong version: %v", got)
		}
	}
	verify(true)
	publish("2.0.0")
	verify(false)
	publish("1.0.0")
	verify(true)
	q.Profile = "blocked"
	verify(false)
	q.Profile = "work"
	check(store.Component.SetEnabled(ctx, id, false))
	verify(false)
	check(store.Uninstall(ctx, id, false, false))
	remaining, err := inventory.Skills(ctx, &pb.ComponentSkillsRequest{}, allowed)
	check(err)
	if len(remaining.Skills) != 0 {
		t.Fatalf("uninstalled skills: %v", remaining)
	}
	verify(false)
}
