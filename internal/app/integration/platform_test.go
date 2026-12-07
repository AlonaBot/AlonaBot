package integration

import (
	"context"
	"slices"
	"strconv"
	"sync"
	"testing"

	"github.com/AlonaBot/AlonaBot/internal/componentresources"
	"github.com/AlonaBot/AlonaBot/internal/development"
	sdkadapter "github.com/AlonaBot/AlonaBot/sdk/adapter"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	permissionapi "github.com/AlonaBot/AlonaBot/sdk/permission"
)

const (
	loopAdapterID = "loop"
	loopPackageID = "loop_platform"
	loopInstance  = "main"
	loopAccount   = "loop-bot"
	loopSession   = "loop:group#topic"
)

// loopOwner 是回环平台声明的群主权限，蕴含标准群管理员。
var loopOwner = permissionapi.Define("loop.owner").Implies(permissionapi.ChatAdmin).LabelKey("permissions.owner")

// sent 保存平台实际收到的一次发送或编辑。
type sent struct {
	Op, Session, ID string
	Chain           message.Chain
}

// sendHook 在平台返回回执前运行，可以读取本次发送的媒体。
type sendHook func(context.Context, sdkadapter.Core, message.Chain) error

// loopPlatform 是只在内存收发消息的真实 SDK Adapter，重连后继续使用同一份记录。
type loopPlatform struct {
	mu      sync.Mutex
	core    sdkadapter.Core
	records []sent
	onSend  sendHook
}

// component 以固定包身份装配回环平台。
func (p *loopPlatform) component() development.Component {
	return development.AdapterComponent(p).WithResources(componentresources.Binding{Resources: componentresources.Resources{
		Manifest: projectManifest(loopPackageID, "1.0.0", "role: adapter", "adapter_id: "+loopAdapterID), AdapterConfigSchema: []byte("{}"),
	}})
}

// Registry 登记平台权限以及按钮、引用格式。
func (*loopPlatform) Registry() *sdkadapter.Registry[*loopAccountInstance] {
	return sdkadapter.NewRegistry[*loopAccountInstance](loopAdapterID).Permissions(loopOwner).
		Support(message.StandardButtons.Key(), sdkadapter.FormatPolicy{}).
		Support(message.StandardQuote.Key(), sdkadapter.FormatPolicy{})
}

// Start 绑定账号的 Core 客户端。
func (p *loopPlatform) Start(_ context.Context, _ sdkadapter.StartRequest, core sdkadapter.Core) (*loopAccountInstance, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.core = core
	return &loopAccountInstance{platform: p, core: core}, nil
}

// sends 返回平台已收到的全部记录。
func (p *loopPlatform) sends() []sent {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.records)
}

// texts 返回平台已收到的消息文本。
func (p *loopPlatform) texts() []string {
	var texts []string
	for _, record := range p.sends() {
		texts = append(texts, record.Chain.Text())
	}
	return texts
}

// loopAccountInstance 是回环平台的一个账号实例。
type loopAccountInstance struct {
	platform *loopPlatform
	core     sdkadapter.Core
}

// Account 返回固定账号。
func (*loopAccountInstance) Account() sdkadapter.Account { return sdkadapter.Account{ID: loopAccount} }

// Stop 结束没有后台任务的账号。
func (*loopAccountInstance) Stop(context.Context) error { return nil }

// SendText 记录一条纯文本消息。
func (i *loopAccountInstance) SendText(ctx context.Context, to string, text message.TextSegment) (*message.SendResult, *errcode.Error) {
	return i.record(ctx, "send", to, "", message.Chain{text})
}

// SendImage 记录一张图片。
func (i *loopAccountInstance) SendImage(ctx context.Context, to string, image message.ImageSegment) (*message.SendResult, *errcode.Error) {
	return i.record(ctx, "send", to, "", message.Chain{image})
}

// SendChain 记录一条组合消息。
func (i *loopAccountInstance) SendChain(ctx context.Context, to string, chain message.Chain) (*message.SendResult, *errcode.Error) {
	return i.record(ctx, "send", to, "", chain)
}

// Edit 记录一次编辑并保留原消息 ID。
func (i *loopAccountInstance) Edit(ctx context.Context, to, id string, chain message.Chain) (*message.SendResult, *errcode.Error) {
	return i.record(ctx, "edit", to, id, chain)
}

// record 保存平台收到的内容并返回成功回执。
func (i *loopAccountInstance) record(ctx context.Context, op, to, id string, chain message.Chain) (*message.SendResult, *errcode.Error) {
	if i.platform.onSend != nil {
		if err := i.platform.onSend(ctx, i.core, chain); err != nil {
			return nil, &errcode.Error{Code: errcode.Internal, Message: err.Error()}
		}
	}
	i.platform.mu.Lock()
	defer i.platform.mu.Unlock()
	if id == "" {
		id = strconv.Itoa(len(i.platform.records) + 1)
	}
	i.platform.records = append(i.platform.records, sent{Op: op, Session: to, ID: id, Chain: chain})
	return &message.SendResult{Status: message.SendAccepted, Session: to, AdapterInstanceID: loopInstance, PrimaryPlatformMessageID: id, PlatformMessageIDs: []string{id}}, nil
}

// incoming 构造默认群聊话题中的用户消息。
func incoming(user, text string, permissions ...string) *message.Event {
	return &message.Event{Type: "message.created", AdapterID: loopAdapterID, AdapterInstanceID: loopInstance, AccountID: loopAccount, Session: loopSession, ChatType: message.ChatGroup,
		Actor:   &message.Actor{ExternalUserID: user, AdapterInstanceID: loopInstance, Permissions: permissions},
		Payload: &message.CreatedPayload{Chain: message.Chain{message.Text(text)}, PlatformMessageID: "source"}}
}

// click 构造用户点击按钮的事件；平台只回传 Core 签发的令牌。
func click(user, token string, permissions ...string) *message.Event {
	ev := incoming(user, "", permissions...)
	ev.Type = "button.clicked"
	ev.Payload = &message.ButtonClickedPayload{ActionID: "forged-action", Value: token, CallbackQueryID: "callback", OriginPlatformMessageID: "source"}
	return ev
}

// buttonTokens 依次返回消息链中各按钮的 Core 令牌。
func buttonTokens(t *testing.T, chain message.Chain) []string {
	t.Helper()
	var tokens []string
	for _, segment := range chain {
		if buttons, ok := segment.(message.ButtonsSegment); ok {
			for _, row := range buttons.Rows {
				for _, button := range row {
					tokens = append(tokens, button.CoreToken)
				}
			}
		}
	}
	if len(tokens) == 0 {
		t.Fatalf("message has no buttons: %+v", chain)
	}
	return tokens
}
