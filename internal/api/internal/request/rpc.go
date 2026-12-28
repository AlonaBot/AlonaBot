package request

import (
	"context"

	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"google.golang.org/protobuf/proto"
)

// Protobuf 将固定 RPC 绑定到请求类型。每次调用使用独立消息，鉴权和解码顺序由业务入口决定。
func Protobuf(prototype proto.Message, handle func(context.Context, router.Caller, *wire.Inbound, proto.Message) wire.Response) router.ServiceFunc {
	message := prototype.ProtoReflect().Type()
	return func(ctx context.Context, caller router.Caller, in *wire.Inbound) wire.Response {
		return handle(ctx, caller, in, message.New().Interface())
	}
}
