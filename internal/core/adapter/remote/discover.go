package remote

import (
	"context"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"google.golang.org/protobuf/proto"
)

// Discover 返回当前实例所属 Session 冻结声明的独立副本。
// 调用方可以安全过滤副本；实例支持另经 Operations 查询，声明不代表实际目标已获准。
// ctx 已结束或原实例不再在线时返回安全错误，不读取接替实例的声明。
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

	// 核验实例与复制声明在同一把锁下完成，避免使用重连后另一个 Session 的目录。
	return proto.CloneOf(p.session.Adapter), nil
}
