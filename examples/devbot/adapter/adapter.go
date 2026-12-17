// Package adapter 提供开发示例的回环平台，通过私有 HTTP 交付标准消息并观察发送。
//
// New 返回的 Adapter 在独立进程和同进程运行中共用工程资源与实例配置。
package adapter

import (
	"context"
	"embed"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/AlonaBot/AlonaBot/sdk/action"
	"github.com/AlonaBot/AlonaBot/sdk/adapter"
	"github.com/AlonaBot/AlonaBot/sdk/component"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	"github.com/AlonaBot/AlonaBot/sdk/web"
)

// adapterID 与组件声明一致，也用作回环事件的 Adapter 标识。
const adapterID = "devloop"

type loopback struct {
	mu       sync.Mutex
	files    map[string]map[string][]byte // mu 保护各实例收到的平台文件。
	clients  map[string]adapter.Core      // mu 保护实例启停与 HTTP 查找。
	sequence atomic.Uint64                // HTTP 注入和发送共享单调递增的消息 ID。
}

// New 创建无需外部平台的回环 Adapter。
func New() adapter.Adapter[*Instance] {
	return &loopback{clients: make(map[string]adapter.Core), files: make(map[string]map[string][]byte)}
}

// RegisterHTTP 登记向开发回环账号交付消息与媒体的私有路由。
func (a *loopback) RegisterHTTP(routes web.Registrar) {
	routes.HTTP(http.MethodPost, "/inject").Handle(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 1. 验证请求参数并取得目标实例的 Core 连接，锁仅覆盖实例表读取。
		id := r.URL.Query().Get("instance")
		text := r.URL.Query().Get("text")
		if id == "" || text == "" {
			http.Error(w, "instance and text are required", http.StatusBadRequest)
			return
		}

		a.mu.Lock()
		core := a.clients[id]
		a.mu.Unlock()
		if core == nil {
			http.Error(w, "instance unavailable", http.StatusServiceUnavailable)
			return
		}

		// 2. 向 Core 投递模拟入站消息，根据回执返回状态。
		number := fmt.Sprint(a.sequence.Add(1))
		chain := message.Chain{message.Text(text)}
		accepted, err := core.Emit(r.Context(), &message.Event{
			ID: number, Type: "message.created", Source: message.SourceAdapter, OccurredAt: time.Now(),
			AdapterID: adapterID, AdapterInstanceID: id, AccountID: id,
			Session: message.SID(id, message.ChatPrivate, "chat", ""), ChatType: message.ChatPrivate,
			Actor:   &message.Actor{ExternalUserID: "user", AdapterInstanceID: id},
			Message: &message.PlatformMessage{PlatformMessageID: number, Chain: chain},
			Payload: &message.CreatedPayload{PlatformMessageID: number, Chain: chain, ToMe: true},
		})
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		if !accepted {
			http.Error(w, "event not accepted: dispatch queue full", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))

	routes.HTTP(http.MethodPost, "/inject-media").Handle(http.HandlerFunc(a.injectMedia))
}

// Start 读取本账号的输出路径，再启动回环账号。
// 配置绑定失败时，不登记新客户端，也不清空已有文件。
// 输出路径留空时仍可发送消息，只是不把发送记录写入文件。
func (a *loopback) Start(ctx *adapter.Context) (*Instance, error) {
	// 1. 从声明的账号配置读取 output。
	// 不解析可能还含凭据的原始 JSON。
	var config struct{ Output string }
	if err := ctx.Config().Bind(&config); err != nil {
		return nil, err
	}

	// 2. 在同一把锁下登记客户端和它的文件表。
	// 首条注入要么看见完整实例，要么看不到这个实例。
	a.mu.Lock()
	a.clients[ctx.InstanceID] = ctx.Core
	a.files[ctx.InstanceID] = make(map[string][]byte)
	a.mu.Unlock()
	slog.Info("loopback instance started", "instance_id", ctx.InstanceID)
	return &Instance{owner: a, account: ctx.InstanceID, output: config.Output}, nil
}

// Instance 保存开发回环账号的运行状态。
type Instance struct {
	owner    *loopback
	account  string
	output   string      // 配置非空时覆盖写入最后一条发送的文本。
	outputMu sync.Mutex  // 串行化同一实例的文件截断与写入，保留完整消息。
	stopped  atomic.Bool // Stop 与 Send 可并发调用。
}

// Account 返回回环账号标识。
func (i *Instance) Account() adapter.Account { return adapter.Account{ID: i.account} }

// send 在实例存活时写入已配置的观察文件，再返回一次真实物理操作的回执。
func (i *Instance) send(_ context.Context, to string, chain message.Chain) (*message.SendResult, *errcode.Error) {
	// 1. 停止后拒绝发送，观察文件的截断与写入在实例锁内完成。
	if i.stopped.Load() {
		return nil, errcode.FailedPrecondition.New("loopback instance has stopped")
	}

	// 原有库模式调用者可以只使用回执，文件观察由实例配置显式启用。
	if i.output != "" {
		i.outputMu.Lock()
		defer i.outputMu.Unlock()
		if err := os.WriteFile(i.output, []byte(chain.Text()), 0o600); err != nil {
			return nil, errcode.Internal.Errorf("write loopback output: %v", err)
		}
	}

	// 2. 为本次操作分配消息 ID，记录原片段与平台确认时间。
	number := fmt.Sprint(i.owner.sequence.Add(1))
	receipt := adapter.NewReceipt(to)
	receipt.Add(message.PartResult{SegmentIndexes: []uint32{0}, Status: message.PartAccepted, PlatformMessageIDs: []string{number}})
	return receipt.Result(time.Now(), nil)
}

// Stop 关闭回环账号的交付入口。
func (i *Instance) Stop(context.Context) error {
	i.stopped.Store(true)
	i.owner.mu.Lock()
	delete(i.owner.clients, i.account)
	delete(i.owner.files, i.account)
	i.owner.mu.Unlock()
	return nil
}

// EchoParams 保存回环动作的文本。
type EchoParams struct {
	Text string `json:"text"`
}

// EchoResult 保存回环动作的响应。
type EchoResult struct {
	Text string `json:"text"`
}

// Echo 定义开发回环平台的会话动作。
var Echo, CallEcho = action.Chat[EchoParams, EchoResult](adapterID).Name("echo").Description("Echo the supplied text").Example(EchoParams{Text: "Hello"}).Effect(action.ReadOnly).Export()

//go:embed plugin.yaml adapter_config_schema.json
var projectFiles embed.FS

// Registry 登记回环平台的发送格式与动作。
func (*loopback) Registry() *adapter.Registry[*Instance] {
	return adapter.NewRegistry[*Instance](adapterID, component.FromFS(projectFiles)).
		Messages(ImageCard.Handle((*Instance).SendMediaCard)).
		Events(MediaReceived).
		Support(message.StandardImage.Key(), adapter.FormatPolicy{Sources: []message.MediaSourceName{message.SourceHTTPSURL, message.SourceInlineBase64, message.SourceMediaRef, message.SourceIncoming}}).
		Actions(Echo.Handle((*Instance).Echo))
}

// SendText 发送一个文本物理操作。
func (i *Instance) SendText(ctx context.Context, to string, s message.TextSegment) (*message.SendResult, *errcode.Error) {
	return i.send(ctx, to, message.Chain{s})
}

// SendMention 独立发送一个提及物理操作。
func (i *Instance) SendMention(ctx context.Context, to string, s message.MentionSegment) (*message.SendResult, *errcode.Error) {
	return i.send(ctx, to, message.Chain{s})
}

// SendImage 发送一个图片物理操作。
func (i *Instance) SendImage(ctx context.Context, to string, s message.ImageSegment) (*message.SendResult, *errcode.Error) {
	return i.send(ctx, to, message.Chain{s})
}

// Echo 将已校验的输入原样返回，不另发消息。
// 会话目标由调用链提供，示例不从参数中读取或改写目标身份。
func (i *Instance) Echo(_ context.Context, _ adapter.ChatTarget, p EchoParams) (EchoResult, error) {
	return EchoResult(p), nil
}
