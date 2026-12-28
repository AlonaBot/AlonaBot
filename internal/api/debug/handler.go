package debug

import (
	"context"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
)

// Handler 将已认证的调试请求绑定到当前 Adapter 或插件 Session。
type Handler struct {
	Adapters     *adapter.Registry
	DebugCall    router.ServiceFunc
	DebugMedia   func(context.Context, router.Caller, adapter.Instance, *pb.AdapterMediaReadRequest) wire.Response
	DebugRelease func(router.Caller)
	Router       *router.Router
}
