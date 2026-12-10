package state

import (
	"testing"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"google.golang.org/protobuf/proto"
	"gorm.io/gorm"
)

// TestPluginOperationsMigration 经真实 SQLite 验证版本 5 升级、操作替换回滚、重开与卸载事务清理。
func TestPluginOperationsMigration(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	s := mustOpen(t, dir)
	for _, id := range []string{"demo", "other"} {
		if err := s.Component.AddInstall(ctx, component.Install{PluginID: id, Role: component.RolePlugin, BuildDigest: []byte{1}}); err != nil {
			t.Fatal(err)
		}
	}

	// 1. 移除唯一新增的表并还原版本号，构造带已有安装记录的版本 5 状态库。
	if err := s.db.Migrator().DropTable("plugin_operation"); err != nil {
		t.Fatal(err)
	}
	if err := s.db.Session(&gorm.Session{AllowGlobalUpdate: true}).Table("schema_version").Update("version", 5).Error; err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = mustOpen(t, dir)
	if installed, err := s.Component.Installs(ctx); err != nil || len(installed) != 2 {
		t.Fatalf("installs after upgrade = %+v, %v", installed, err)
	}
	first := &pb.ToolOperationSpec{Name: "agent/probe", DefaultPolicy: pb.ToolPolicy_TOOL_POLICY_ALLOW}
	second := &pb.ToolOperationSpec{Name: "mcp/files/write", DefaultPolicy: pb.ToolPolicy_TOOL_POLICY_CONFIRM, Effect: pb.ToolEffect_TOOL_EFFECT_WRITE}
	for _, id := range []string{"demo", "other"} {
		if err := s.Component.ReplaceOperations(ctx, id, []*pb.ToolOperationSpec{first}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Component.ReplaceOperations(ctx, "demo", []*pb.ToolOperationSpec{second}); err != nil {
		t.Fatal(err)
	}

	// 2. 冲突写入回滚删除阶段，关闭重开仍保留完整的新目录。
	if err := s.Component.ReplaceOperations(ctx, "demo", []*pb.ToolOperationSpec{first, first}); err == nil {
		t.Fatal("duplicate operations unexpectedly succeeded")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = mustOpen(t, dir)
	got, err := s.Component.ListOperations(ctx, "demo")
	if err != nil || len(got) != 1 || !proto.Equal(got[0], second) {
		t.Fatalf("persisted operations = %v, %v", got, err)
	}
	if err := s.Component.DeleteOperations(ctx, "demo"); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Component.ListOperations(ctx, "demo"); err != nil || len(got) != 0 {
		t.Fatalf("deleted operations = %v, %v", got, err)
	}
	if err := s.Component.ReplaceOperations(ctx, "demo", []*pb.ToolOperationSpec{second}); err != nil {
		t.Fatal(err)
	}

	// 3. 保留数据的卸载也清除动态目录，其他插件的记录保持可读。
	if err := s.Uninstall(ctx, "demo", false, false); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Component.ListOperations(ctx, "demo"); err != nil || len(got) != 0 {
		t.Fatalf("uninstalled operations = %v, %v", got, err)
	}
	got, err = s.Component.ListOperations(ctx, "other")
	if err != nil || len(got) != 1 || !proto.Equal(got[0], first) {
		t.Fatalf("other plugin operations = %v, %v", got, err)
	}
}
