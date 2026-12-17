package remote

import (
	"context"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"google.golang.org/protobuf/proto"
)

// Discover 复制当前 Session 注册时提交的声明，调用方可以直接筛选副本。
// 要确认这个实例实际支持哪些操作，另查 Operations。声明本身不授予执行权限。
// ctx 已结束或实例已经更换时，返回错误而不是读取新实例的声明。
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

	// 检查完实例后先复制声明，再释放锁。这样不会在重连时误读新 Session 的声明。
	return proto.CloneOf(p.session.Adapter), nil
}
