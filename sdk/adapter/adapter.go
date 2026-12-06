// Package adapter 定义独立 Adapter 进程的平台接入接口。
//
// [Adapter] 创建账号实例，[Registry] 冻结声明与分发，[MediaSource] 提供可选的平台文件读取。
// [Editor] 提供可选的消息编辑入口，[CommandSynchronizer] 提供命令菜单同步，
// [Registry.WithCheck] 登记只读平台组合检查。
// [Core] 将事件与游标交给宿主，并读取出站媒体。
// 实例配置只在启动请求中传递；生命周期由 sdk.RunAdapter 管理。
// 包级 HTTP 路由由 [HTTPRegistrar] 声明，Listener 随 Session 托管。
package adapter

import (
	"context"
	"time"

	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	"github.com/AlonaBot/AlonaBot/sdk/web"
)

// Account 保存已经平台验证的账号身份。
type Account struct {
	ID          string
	DisplayName string // 空值表示平台没有提供展示名
	Username    string // 平台上可寻址的账号标识；空值表示平台没有用户名
}

// StartRequest 携带实例配置与 Core 已保存的不透明游标。
type StartRequest struct {
	InstanceID string
	ConfigJSON []byte // 含凭证，只在实例启动时使用
	Cursor     []byte
}

// Core 绑定一个实例，交付事件、推进游标、报告致命故障并读取出站媒体。
type Core interface {
	// Deliver 交付事件与游标；accepted=false 表示队列满而丢弃，游标已持久化，Adapter 不重放。
	Deliver(ctx context.Context, ev *message.Event, cursor []byte) (accepted bool, err error)
	// SaveCursor 保存没有事件时推进的接收游标。
	SaveCursor(ctx context.Context, cursor []byte) error
	// ReportFailure 关闭实例交付入口；调用后 Deliver 返回错误。
	ReportFailure(ctx context.Context, safe *errcode.Error) error
	// ReadMedia 读取 Core 为当前 Adapter Session 签发的只读媒体令牌。
	ReadMedia(ctx context.Context, token string, offset uint64, length uint32) ([]byte, uint64, bool, error)
	// MediaURL 为本次发送的只读令牌取得临时 URL；baseURL 为空时使用 Core 配置。
	MediaURL(ctx context.Context, token, baseURL string) (url string, expiresAt time.Time, err error)
}

// MediaSource 提供实例可选的平台文件读取能力，length 为 1～1 MiB。
// 未实现此接口的实例在收到 adapter.media.read 时返回 UNSUPPORTED。
type MediaSource interface {
	ReadPlatformFile(ctx context.Context, fileID string, offset uint64, length uint32) ([]byte, uint64, bool, error)
}

// Instance 提供平台账号的身份与生命周期。
type Instance interface {
	// Account 返回平台验证后的账号身份。
	Account() Account
	// Stop 等待平台接收结束；此后 Deliver 和 SaveCursor 返回 FAILED_PRECONDITION。
	Stop(ctx context.Context) error
}

// Adapter 提供平台注册表并创建同类型的账号实例。
type Adapter[I Instance] interface {
	Registry() *Registry[I]
	// Start 验证凭证与账号并启动接收，Core 客户端在实例停止前有效。
	Start(ctx context.Context, req StartRequest, core Core) (I, error)
}

// HTTPRegistrar 声明随 Session 托管的路由与配置页面。
// SDK 在每次启动时调用一次，方法返回后登记器即冻结。
type HTTPRegistrar interface {
	// RegisterHTTP 同步登记本次 Session 的 HTTP 路由。
	RegisterHTTP(web.Registrar)
}

// NodesReader 读取合并转发资源或同会话消息引用，返回完整递归节点及部分错误。
type NodesReader interface {
	ReadNodes(ctx context.Context, to string, segment message.ForwardSegment) ([]message.ForwardItem, *errcode.Error)
}
