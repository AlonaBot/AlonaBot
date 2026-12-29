package profiles

import (
	"sync"
	"testing"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/policy"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
)

// TestProfileSetRequiresAdmin 验证写入前按父调用的账号和用户核对管理员权限。
func TestProfileSetRequiresAdmin(t *testing.T) {
	handler := RPCHandler{CatalogLock: new(sync.Mutex), Policy: &policy.Policy{}}
	handler.Policy.SetAdmins([]policy.Admin{{AdapterID: "one", UserID: "admin"}})
	// 持有目录锁，让通过授权的请求在实际写入之前返回。
	handler.CatalogLock.Lock()
	defer handler.CatalogLock.Unlock()
	caller := router.Caller{PluginID: "demo"}
	parent := &router.Invocation{PluginID: caller.PluginID, DefaultTarget: &pb.Target{AdapterId: "one"}, Event: &pb.Event{Actor: &pb.Actor{ExternalUserId: "member"}}}
	in := &wire.Inbound{Target: wire.ServiceProfileSet, ParentCallID: 1, ParentAttach: parent, Payload: wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF, SchemaID: validate.SchemaID(&pb.ProfileSetRequest{}), SchemaVersion: validate.SchemaVersion}}
	call := func() pb.ErrorCode {
		return handler.callProfile(t.Context(), caller, in, &pb.ProfileSetRequest{}).Err.GetCode()
	}
	if code := call(); code != pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED {
		t.Fatalf("member: %v", code)
	}
	parent.Event.Actor.ExternalUserId = "admin"
	if code := call(); code != pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION {
		t.Fatalf("admin: %v", code)
	}
	parent.DefaultTarget.AdapterId = "two"
	if code := call(); code != pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED {
		t.Fatalf("other adapter: %v", code)
	}
}
