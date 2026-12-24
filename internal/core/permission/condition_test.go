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
