package component_test

import (
	"context"
	"errors"
	"testing"

	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
)

// mustOpen 打开 dir 的状态库，测试结束时关闭。
func mustOpen(t *testing.T, dir string) *component.Store {
	t.Helper()
	s, err := state.Open(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s.Component
}

// TestCommitActiveChecksExpectedOld 验证陈旧、重复、外来及缺失代次被拒绝，且启用状态可持久化。
func TestCommitActiveChecksExpectedOld(t *testing.T) {
	ctx := context.Background()
	s := mustOpen(t, t.TempDir())
	for _, id := range []string{"a", "b"} {
		if err := s.AddInstall(ctx, component.Install{Role: component.RolePlugin, PluginID: id, Source: "local", Entrypoint: "x", BuildDigest: []byte{1}}); err != nil {
			t.Fatal(err)
		}
	}
	for _, g := range []struct {
		plugin string // 代次所属插件
		gen    string // 代次 ID
	}{{"a", "a-g1"}, {"a", "a-g2"}, {"a", "a-g3"}, {"b", "b-g1"}} {
		if err := s.AddGeneration(ctx, g.plugin, g.gen, `{}`); err != nil {
			t.Fatal(err)
		}
	}
	if g, _ := s.Active(ctx, "a"); g != "" {
		t.Fatalf("Active should be empty before commit, got %q", g)
	}
	if err := s.CommitActive(ctx, "a", "", "a-g1"); err != nil {
		t.Fatal(err)
	}
	// 两个候选都以「无 Active」为前提：后到的那个是陈旧候选。
	if err := s.CommitActive(ctx, "a", "", "a-g2"); !errors.Is(err, component.ErrStaleGeneration) {
		t.Fatalf("stale expected generation should be rejected, got %v", err)
	}
	if g, _ := s.Active(ctx, "a"); g != "a-g1" {
		t.Fatalf("Active should stay a-g1 after a stale commit fails, got %q", g)
	}
	if err := s.CommitActive(ctx, "a", "a-g1", "a-g2"); err != nil {
		t.Fatal(err)
	}
	if err := s.CommitActive(ctx, "a", "a-g2", "a-g1"); err == nil {
		t.Fatal("a committed generation cannot be committed again (recovery must use a new generation)")
	}
	if err := s.CommitActive(ctx, "a", "a-g2", "b-g1"); err == nil {
		t.Fatal("another plugin's generation cannot be committed as Active")
	}
	if err := s.CommitActive(ctx, "a", "a-g2", "missing"); err == nil {
		t.Fatal("a nonexistent generation cannot be committed")
	}
	if g, _ := s.Active(ctx, "a"); g != "a-g2" {
		t.Fatalf("a failed commit should not change Active, got %q", g)
	}
	if err := s.CommitActive(ctx, "nope", "", "a-g3"); !errors.Is(err, database.ErrNotFound) {
		t.Fatalf("an uninstalled plugin should return database.ErrNotFound, got %v", err)
	}
	if err := s.SetEnabled(ctx, "a", true); err != nil {
		t.Fatal(err)
	}
	if e, _ := s.Enabled(ctx, "a"); !e {
		t.Fatal("enabled state was not persisted")
	}
}
