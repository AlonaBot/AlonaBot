package remote

import (
	"context"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"google.golang.org/protobuf/proto"
)

// Discover 在同一实例和 Session 中读取冻结声明与运行能力；返回副本以便按调用者过滤。
func (i *instance) Discover(ctx context.Context) (*pb.AdapterDescriptor, *pb.ErrorInfo) {
	if err := ctx.Err(); err != nil {
		return nil, messageCheckError(err)
	}
	p := i.process
	p.mu.Lock()
	defer p.mu.Unlock()
	if !i.running || p.session == nil || p.session.Session != i.session || p.instances[i.id] != i {
		return nil, &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_UNAVAILABLE, SafeMessage: "adapter instance is unavailable"}
	}
	return proto.CloneOf(p.session.Adapter), nil
}
