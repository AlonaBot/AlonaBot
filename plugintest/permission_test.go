package plugintest

import (
	"fmt"
	"testing"

	"github.com/AlonaBot/AlonaBot/internal/shared/componentresources"
	"github.com/AlonaBot/AlonaBot/sdk"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	"github.com/AlonaBot/AlonaBot/sdk/permission"
	"github.com/AlonaBot/AlonaBot/sdk/permission/caller"
	"github.com/AlonaBot/AlonaBot/sdk/rpc"
	"google.golang.org/protobuf/types/known/emptypb"
)

// TestRPCPermissionBranches 验证从 SDK 注册到 Core 派发始终按同一分支匹配调用方和用户。
func TestRPCPermissionBranches(t *testing.T) {
	suite := New(t).Admin("root")
	suite.bindings = make(map[*sdk.Plugin]componentresources.Binding)
	add := func(id string) *sdk.Plugin {
		p := sdk.NewPlugin()
		suite.Plugin(p)
		suite.bindings[p] = componentresources.Binding{Resources: componentresources.Resources{
			Manifest: []byte(fmt.Sprintf("id: %s\nname: %s\nversion: 0.1.0\nauthor: AlonaBot\nrole: plugin\nsource: github.com/AlonaBot/AlonaBot\n", id, id)),
		}}
		return p
	}
	method := rpc.Proto[*emptypb.Empty, *emptypb.Empty]("provider/review")
	required := caller.ID("a").And(permission.Admin).Or(caller.ID("b").And(permission.User))
	add("provider").RPC(method).Permission(required).Handle(func(*sdk.RPCContext, *emptypb.Empty) (*emptypb.Empty, error) { return &emptypb.Empty{}, nil })
	for _, id := range []string{"a", "b", "other"} {
		add(id).Command(id).Handle(func(c *sdk.CommandContext) (message.Content, error) {
			_, err := method.Call(c, &emptypb.Empty{})
			if errcode.Of(err) == errcode.PermissionDenied {
				return message.Text("denied"), nil
			}
			return message.Text("allowed"), err
		})
	}
	h := suite.Start()
	for _, tc := range []struct{ command, user, want string }{
		{"/a", "alice", "denied"}, {"/a", "root", "allowed"},
		{"/b", "alice", "allowed"}, {"/other", "root", "denied"},
	} {
		h.Text(Group("room"), User{ID: tc.user}, tc.command).RequireReply(t, tc.want)
	}
}
