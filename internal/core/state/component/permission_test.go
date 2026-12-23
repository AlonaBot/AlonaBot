package component

import (
	"path/filepath"
	"strings"
	"testing"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

// TestRoutePermissionRegistrationAndRestore 在有效命令后追加损坏声明，检查注册和恢复都拒绝整份路由。
func TestRoutePermissionRegistrationAndRestore(t *testing.T) {
	db, conn, _, err := database.Open(t.Context(), filepath.Join(t.TempDir(), "routes.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := conn.Close(); err != nil {
			t.Error(err)
		}
	}()
	if err := db.Migrator().CreateTable(&routeSnapshotRecord{}); err != nil {
		t.Fatal(err)
	}
	command := func(id string) *pb.RouteDescriptor {
		return &pb.RouteDescriptor{
			RouteId: id, Kind: pb.RouteKind_ROUTE_KIND_COMMAND,
			Permission: &pb.Permission{Node: &pb.Permission_Anyone{Anyone: true}},
			Spec:       &pb.RouteDescriptor_Command{Command: &pb.CommandSpec{Match: pb.CommandMatch_COMMAND_MATCH_PATH, Path: []string{id}}},
		}
	}
	reg := &pb.Register{CandidateConfigJson: "{}", Routes: []*pb.RouteDescriptor{command("first"), command("second")}}
	if err := validate.Register(reg); err != nil {
		t.Fatal(err)
	}
	unknown := &pb.Permission{Node: &pb.Permission_User{User: "admin"}}
	unknown.ProtoReflect().SetUnknown([]byte{0x78, 1})
	for name, p := range map[string]*pb.Permission{
		"missing":       nil,
		"unknown":       {},
		"empty group":   {Node: &pb.Permission_All{All: &pb.PermissionGroup{}}},
		"empty name":    {Node: &pb.Permission_User{}},
		"unknown field": {Node: &pb.Permission_Any{Any: &pb.PermissionGroup{Children: []*pb.Permission{reg.Routes[0].Permission, unknown}}}},
	} {
		t.Run(name, func(t *testing.T) {
			reg.Routes[1].Permission = p
			if err := validate.Register(reg); err == nil {
				t.Fatal("accepted invalid registration")
			}
			row := routeSnapshotRecord{PluginID: "demo", GenerationID: name}
			for _, r := range reg.Routes {
				data, err := proto.Marshal(r)
				if err != nil {
					t.Fatal(err)
				}
				row.Routes = protowire.AppendBytes(row.Routes, data)
			}
			if err := db.Create(&row).Error; err != nil {
				t.Fatal(err)
			}
			got, err := readRouteSnapshot(db, row.PluginID, name, nil)
			if err == nil || !strings.Contains(err.Error(), "restore route permission") || len(got.Routes) != 0 {
				t.Fatalf("restore = %v, %v", got, err)
			}
		})
	}
}
