package plugintest

import (
	"context"
	"encoding/base64"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/componentresources"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk/adapter"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

type testAdapter struct {
	h          *Harness
	descriptor adapter.Descriptor
	actions    []adapter.ActionBinding[*testInstance]
}

// resources 返回本套件 Adapter 的合成 manifest 和实例 Schema。
func (a *testAdapter) resources() componentresources.Binding {
	// %q 保留用户指定 ID 的边界；工程身份仍由正式 manifest 解析器校验。
	project := fmt.Sprintf("id: %s\nname: Plugin test adapter\nversion: 0.1.0\nauthor: AlonaBot\nrole: adapter\nadapter_id: %q\ndescription: Loopback test adapter\nsource: github.com/AlonaBot/AlonaBot\n", adapterComponentID+"_"+a.descriptor.AdapterID, a.descriptor.AdapterID)
	return componentresources.Binding{Resources: componentresources.Resources{Manifest: []byte(project), AdapterConfigSchema: []byte(`{}`)}}
}

// Registry 绑定套件真实 Session 的平台定义和按账号配置的组合检查。
func (a *testAdapter) Registry() *adapter.Registry[*testInstance] {
	registry := adapter.NewRegistry[*testInstance](a.descriptor.AdapterID).
		Actions(a.actions...).
		WithCombinations(a.descriptor.Combinations...).
		Support(message.StandardMarkdown.Key(), adapter.FormatPolicy{}).
		Support(message.StandardQuote.Key(), adapter.FormatPolicy{}).
		Support(message.StandardButtons.Key(), adapter.FormatPolicy{}).
		WithCheck(func(i *testInstance, _ context.Context, _ string, chain message.Chain) (message.SupportStatus, *errcode.Error) {
			if safe := i.checkSend(chain); safe != nil {
				return message.SupportUnsupported, safe
			}
			return message.SupportUnknown, nil
		})
	for _, definition := range a.descriptor.Permissions {
		registry.Permissions(fixturePermission{definition})
	}
	for _, definition := range a.descriptor.Events {
		registry.Events(fixtureEvent{definition})
	}
	for _, definition := range a.descriptor.Actions {
		registry.Actions(bindFixtureAction(fixtureAction{definition}))
	}
	return registry
}

// Start 发布真实 Session 绑定的交付入口，返回固定账号实例。
func (a *testAdapter) Start(_ context.Context, req adapter.StartRequest, core adapter.Core) (*testInstance, error) {
	config := a.h.instances[req.InstanceID]
	a.h.mu.Lock()
	a.h.cores[req.InstanceID] = core
	a.h.mu.Unlock()
	return &testInstance{testAdapter: a, config: config, core: core, menus: map[menuLocation][]adapter.CommandMenuEntry{}}, nil
}

type testInstance struct {
	*testAdapter
	config InstanceConfig
	core   adapter.Core
	menus  map[menuLocation][]adapter.CommandMenuEntry
}

// Account 返回固定的测试机器人账号。
func (a *testInstance) Account() adapter.Account { return adapter.Account{ID: a.config.AccountID} }

// Stop 结束测试实例；套件没有独立接收循环。
func (a *testInstance) Stop(context.Context) error { return nil }

// SendChain 按实例能力预检整条链，通过后记录一个覆盖全部片段的操作。
func (a *testInstance) SendChain(ctx context.Context, to string, chain message.Chain) (*message.SendResult, *errcode.Error) {
	return a.record(ctx, "send", to, "", chain)
}

// Edit 按实例能力预检编辑，并保留被编辑消息的句柄。
func (a *testInstance) Edit(ctx context.Context, to string, id string, chain message.Chain) (*message.SendResult, *errcode.Error) {
	return a.record(ctx, "edit", to, message.Ref(to, id, a.config.InstanceID), chain)
}

// record 检查账号能力并记录实际消息操作，返回同一物理消息的回执和平台错误。
func (a *testInstance) record(ctx context.Context, op string, to string, edited string, chain message.Chain) (*message.SendResult, *errcode.Error) {
	indexes := make([]uint32, len(chain))
	for i := range indexes {
		indexes[i] = uint32(i)
	}
	name := "message." + op
	var safe *errcode.Error
	if !a.supports(name) {
		safe = errcode.Unsupported.New("adapter capability is not declared: " + name)
	} else {
		safe = a.checkCapabilities(chain)
	}
	if safe != nil {
		result := &message.SendResult{Status: message.SendRejected, Session: to, AdapterInstanceID: a.config.InstanceID,
			PartResults: []message.PartResult{{PartIndex: 0, SegmentIndexes: indexes, Status: message.PartRejected, Error: safe}}}
		call := a.call(ctx, name, to)
		call.Chain = chain
		call.SendResult = result
		call.Err = safe
		a.h.recordCall(call)
		return result, safe
	}

	a.h.mu.Lock()
	var id string
	if op == "edit" {
		_, id, _, _ = message.ParseRef(edited)
	} else {
		a.h.messageID++
		id = strconv.FormatUint(a.h.messageID, 10)
	}
	a.h.mu.Unlock()
	result := &message.SendResult{Status: message.SendAccepted, Session: to, AdapterInstanceID: a.config.InstanceID, PlatformMessageIDs: []string{id}, PrimaryPlatformMessageID: id, ProviderAcceptedAt: time.Now(), PartResults: []message.PartResult{{PartIndex: 0, SegmentIndexes: indexes, Status: message.PartAccepted, PlatformMessageIDs: []string{id}}}}
	call := a.call(ctx, "message."+op, to)
	call.Chain = chain
	call.MessageIDs = []string{id}
	call.SendResult = result
	captured, mediaErr := a.capture(ctx, chain)
	if mediaErr != nil {
		safe = errcode.Unavailable.New(mediaErr.Error())
		result = nil
	} else if op == "send" && a.config.Behavior.Send != nil {
		result, safe = a.config.Behavior.Send(ctx, call)
	} else if op == "edit" && a.config.Behavior.Edit != nil {
		result, safe = a.config.Behavior.Edit(ctx, call)
	}
	call.SendResult, call.Err = result, safe
	a.h.mu.Lock()
	a.h.sends = append(a.h.sends, Sent{eventID: a.h.traceOwners[call.TraceID], AdapterID: a.config.AdapterID, InstanceID: a.config.InstanceID, AccountID: a.config.AccountID, TraceID: call.TraceID, Op: op, To: to, Chain: chain, Edited: edited, Result: result, Err: safe, Media: captured})
	a.h.mu.Unlock()
	a.h.recordCall(call)
	return result, safe
}

// call 用实例身份、目标和当前 trace 构造平台调用记录。
func (a *testInstance) call(ctx context.Context, operation, to string) Call {
	return Call{Operation: operation, AdapterID: a.config.AdapterID, InstanceID: a.config.InstanceID, AccountID: a.config.AccountID, To: to, TraceID: wire.TraceID(ctx)}
}

// capture 递归读取消息中的媒体，失败时返回已经收集的媒体与原始错误。
func (a *testInstance) capture(ctx context.Context, chain message.Chain) ([]Media, error) {
	var result []Media
	for _, segment := range chain {
		// 1. 定位当前片段的媒体源；转发节点按原顺序递归采集。
		var source message.MediaSource
		var name string
		switch s := segment.(type) {
		case message.ImageSegment:
			source = s.Source
		case message.VideoSegment:
			source = s.Source
		case message.VoiceSegment:
			source = s.Source
		case message.FileSegment:
			source = s.Source
			name = s.Filename
		case message.ForwardSegment:
			for _, item := range s.Items {
				nested, err := a.capture(ctx, item.Chain)
				if err != nil {
					return result, err
				}
				result = append(result, nested...)
			}
		default:
			continue
		}

		if source.MediaRef == "" && source.PlatformFile == "" && source.InlineBase64 == "" {
			continue
		}

		// 2. 按来源读取完整媒体内容，读取失败时返回此前采集成功的媒体。
		var data []byte
		if source.MediaRef != "" {
			var offset uint64
			for {
				chunk, next, eof, err := a.core.ReadMedia(ctx, source.MediaRef, offset, wire.MaxMediaChunk)
				data = append(data, chunk...)
				if err != nil {
					return result, err
				}
				if eof {
					break
				}
				offset = next
			}
		} else if source.PlatformFile != "" {
			var offset uint64
			for {
				chunk, next, eof, err := a.ReadPlatformFile(ctx, source.PlatformFile, offset, wire.MaxMediaChunk)
				data = append(data, chunk...)
				if err != nil {
					return result, err
				}
				if eof {
					break
				}
				offset = next
			}
		} else {
			decoded, err := base64.StdEncoding.DecodeString(source.InlineBase64)
			if err != nil {
				return result, err
			}
			data = decoded
		}

		result = append(result, Media{Data: data, MIME: source.MIME, Filename: name})
	}
	return result, nil
}

// supports 同时核对账号启用列表和显式能力声明。
func (a *testInstance) supports(name string) bool {
	return slices.Contains(a.config.Capabilities, name) &&
		slices.ContainsFunc(a.config.Descriptor.Capabilities, func(c message.Capability) bool {
			return c.Name == name && c.Version == 1 && c.Supported
		})
}

// checkSend 在套件发送前核对通用发送能力及整链的格式组合。
func (a *testInstance) checkSend(chain message.Chain) *errcode.Error {
	const name = "message.send"
	if !a.supports(name) {
		return errcode.Unsupported.New("adapter capability is not declared: " + name)
	}
	return a.checkCapabilities(chain)
}

// checkCapabilities 按片段收集账号所需能力，并核对套件声明的组合规则。
func (a *testInstance) checkCapabilities(chain message.Chain) *errcode.Error {
	var required []string
	media := 0
	for _, segment := range chain {
		switch data := segment.(type) {
		case message.ImageSegment, message.VideoSegment:
			media++
			if media == 2 {
				required = append(required, "message.album")
			}
			continue
		case message.ReferenceSegment:
			required = append(required, "message.reference")
			continue
		case message.ButtonsSegment:
			required = append(required, "message.buttons")
			continue
		case message.MarkdownSegment:
			required = append(required, "message.markdown")
		case message.TextSegment:
			if data.Format == message.FormatMarkdown {
				required = append(required, "message.markdown")
			}
		case message.ForwardSegment:
			required = append(required, "message.forward")
			for _, item := range data.Items {
				if safe := a.checkCapabilities(item.Chain); safe != nil {
					return safe
				}
			}
		}

		// 引用和按钮属于元数据；其他内容会分隔相邻图片、视频组成的相册。
		media = 0
	}

	for _, name := range required {
		if !a.supports(name) {
			return errcode.Unsupported.New("adapter capability is not declared: " + name)
		}
	}
	return nil
}

// 保持编译期接口检查，防止测试 Adapter 绕过标准编辑入口。
var _ adapter.Editor = (*testInstance)(nil)

// SendText 提供测试平台的独立片段发送。
func (i *testInstance) SendText(ctx context.Context, to string, s message.TextSegment) (*message.SendResult, *errcode.Error) {
	return i.SendChain(ctx, to, message.Chain{s})
}

// SendMention 提供测试平台的独立片段发送。
func (i *testInstance) SendMention(ctx context.Context, to string, s message.MentionSegment) (*message.SendResult, *errcode.Error) {
	return i.SendChain(ctx, to, message.Chain{s})
}

// SendImage 提供测试平台的独立片段发送。
func (i *testInstance) SendImage(ctx context.Context, to string, s message.ImageSegment) (*message.SendResult, *errcode.Error) {
	return i.SendChain(ctx, to, message.Chain{s})
}

// SendVideo 提供测试平台的独立片段发送。
func (i *testInstance) SendVideo(ctx context.Context, to string, s message.VideoSegment) (*message.SendResult, *errcode.Error) {
	return i.SendChain(ctx, to, message.Chain{s})
}

// SendVoice 提供测试平台的独立片段发送。
func (i *testInstance) SendVoice(ctx context.Context, to string, s message.VoiceSegment) (*message.SendResult, *errcode.Error) {
	return i.SendChain(ctx, to, message.Chain{s})
}

// SendFile 提供测试平台的独立片段发送。
func (i *testInstance) SendFile(ctx context.Context, to string, s message.FileSegment) (*message.SendResult, *errcode.Error) {
	return i.SendChain(ctx, to, message.Chain{s})
}

// SendForward 提供测试平台的独立片段发送。
func (i *testInstance) SendForward(ctx context.Context, to string, s message.ForwardSegment) (*message.SendResult, *errcode.Error) {
	return i.SendChain(ctx, to, message.Chain{s})
}
