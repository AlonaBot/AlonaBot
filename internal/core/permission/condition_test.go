package permission_test

import (
	"testing"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	core "github.com/AlonaBot/AlonaBot/internal/core/permission"
	"google.golang.org/protobuf/encoding/protojson"
)

// TestCallerBranches 验证调用方覆盖、目录可见性和缺少用户时的权限判断。
func TestCallerBranches(t *testing.T) {
	tree := new(pb.Permission)
	if err := protojson.Unmarshal([]byte(`{"any":{"children":[{"all":{"children":[{"caller":{"id":"a"}},{"user":"admin"}]}},{"all":{"children":[{"caller":{"id":"b"}},{"user":"user"}]}}]}}`), tree); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []pb.RouteKind{pb.RouteKind_ROUTE_KIND_SERVICE, pb.RouteKind_ROUTE_KIND_TOOL} {
		route := &pb.RouteDescriptor{Kind: kind, Permission: tree}
		if err := validate.RoutePermission(route); err != nil {
			t.Fatal(err)
		}
		route.Permission = &pb.Permission{Node: &pb.Permission_Any{Any: tree.GetAny().Children[0].GetAll()}}
		if validate.RoutePermission(route) == nil {
			t.Fatal("uncovered user branch accepted")
		}
	}
	for _, tc := range []struct {
		id, user string
		discover bool
		want     core.Result
	}{
		{"b", "", false, core.Denied},
		{"provider", "", false, core.Denied},
		{"", "user", false, core.Allowed},
		{"a", "", true, core.Allowed},
		{"other", "", true, core.Denied},
	} {
		in := core.Input{Caller: tc.id, Provider: "provider", Discover: tc.discover}
		if tc.user != "" {
			in.Granted = []string{tc.user}
		}
		if got, err := in.Evaluate(t.Context(), tree); err != nil || got != tc.want {
			t.Errorf("%+v: got %v, %v", tc, got, err)
		}
	}
}

// TestExtractAndRestrictUser 验证纯用户权限提取与管理员附加权限的 AND 叠加结果。
func TestExtractAndRestrictUser(t *testing.T) {
	mustJSON := func(p *pb.Permission) string {
		t.Helper()
		raw, err := protojson.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	callerOnly := &pb.Permission{Node: &pb.Permission_Caller{Caller: &pb.CallerPermission{Match: &pb.CallerPermission_Any{Any: true}}}}
	if got := mustJSON(core.ExtractUser(callerOnly)); got != `{"anyone":true}` {
		t.Fatalf("caller only extract = %s", got)
	}
	callerAndAdmin := &pb.Permission{Node: &pb.Permission_All{All: &pb.PermissionGroup{Children: []*pb.Permission{
		callerOnly,
		{Node: &pb.Permission_User{User: "admin"}},
	}}}}
	if got := mustJSON(core.ExtractUser(callerAndAdmin)); got != `{"user":"admin"}` {
		t.Fatalf("caller and admin extract = %s", got)
	}
	// 无声明限制叠加单权限时直接返回该用户节点。
	if got := mustJSON(core.RestrictUser(callerOnly, []string{"chat_admin"})); got != `{"user":"chat_admin"}` {
		t.Fatalf("restrict anyone = %s", got)
	}
	// 叠加与声明相同的单权限时不重复包裹 all。
	if got := mustJSON(core.RestrictUser(callerAndAdmin, []string{"admin"})); got != `{"user":"admin"}` {
		t.Fatalf("restrict same admin = %s", got)
	}
	// 声明 admin 再叠加平台权限时保留 AND 关系，防止放宽组件声明。
	restricted := core.RestrictUser(callerAndAdmin, []string{"onebot11.group_owner", "telegram.chat_owner"})
	if core.User(restricted, []string{"onebot11.group_owner"}) {
		t.Fatal("missing declared admin should not pass AND restriction")
	}
	if !core.User(restricted, []string{"admin", "onebot11.group_owner"}) {
		t.Fatal("user with both admin and platform permission should pass")
	}
}
