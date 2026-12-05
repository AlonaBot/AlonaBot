package adapter

import (
	"context"

	"github.com/AlonaBot/AlonaBot/contracts/markdown"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/convert"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// checkMessage 检查 Core 授权后的原始来源及平台组合，保留预检状态和安全错误。
func (b *boundAdapter[I]) checkMessage(instance Instance, ctx context.Context, target *pb.Target, raw *pb.MessageChain, reply *pb.AdapterMarkdownReply) (message.SupportStatus, *errcode.Error) {
	rendered, safe := b.checkChain(raw, false, reply)
	if safe != nil {
		return message.SupportUnsupported, safe
	}
	if _, safe := b.prepareSegments(convert.ChainFromProto(rendered, target)); safe != nil {
		return message.SupportUnsupported, safe
	}
	if reply != nil {
		raw = rendered
	}
	return b.checkCombination(instance.(I), ctx, convert.SessionFromProto(target), convert.ChainFromProto(raw, target))
}

// checkCombination 执行冻结的只读回调，保留合法状态与安全错误，拒绝未知状态值。
func (b *boundAdapter[I]) checkCombination(instance I, ctx context.Context, to string, chain message.Chain) (message.SupportStatus, *errcode.Error) {
	if b.check == nil {
		return message.SupportUnknown, nil
	}

	status, safe := b.check(instance, ctx, to, chain)
	switch status {
	case message.SupportSupported, message.SupportUnknown, message.SupportUnsupported:
		return status, safe
	default:
		return message.SupportUnknown, errcode.InvalidArgument.New("invalid adapter check status")
	}
}

// send 在整链检查后执行整链或逐段发送，保留物理回执及首个安全错误。
func (b *boundAdapter[I]) send(instance Instance, ctx context.Context, target *pb.Target, raw *pb.MessageChain, reply *pb.AdapterMarkdownReply) (*message.SendResult, *errcode.Error) {
	// 1. 在任何发送之前检查结构、支持策略及所有扩展载荷。
	rendered, safe := b.checkChain(raw, true, reply)
	if safe != nil {
		return nil, safe
	}
	to := convert.SessionFromProto(target)
	chain := convert.ChainFromProto(rendered, target)
	operations, safe := b.prepareSegments(chain)
	if safe != nil {
		return nil, safe
	}

	// 按钮和受管媒体由 Core 用签发前的原链预检。租约会替换来源类别，签发会补入令牌。
	if !validate.NeedsSendPreparation(raw) {
		original := chain
		if rendered != raw && reply == nil {
			original = convert.ChainFromProto(raw, target)
		}
		status, safe := b.checkCombination(instance.(I), ctx, to, original)
		if safe != nil {
			return nil, safe
		}
		if status == message.SupportUnsupported {
			return nil, errcode.Unsupported.New("adapter rejected message combination")
		}
	}

	// 2. 整链发送优先，默认分发负责汇总各实际执行的独立片段。
	if safe := sendContextError(ctx); safe != nil {
		if !b.chain {
			return sendSegments(instance.(I), ctx, to, target.GetAdapterInstanceId(), operations)
		}
		return nil, safe
	}
	if b.chain {
		return instance.(ChainSender).SendChain(ctx, to, chain)
	}
	return sendSegments(instance.(I), ctx, to, target.GetAdapterInstanceId(), operations)
}

// checkChain 按冻结格式和扩展结构检查整链，再返回 Markdown 渲染副本；raw 保持原值。
// prepared 表示 Core 已完成来源准入，reply 非 nil 时复用既有 Markdown 回复描述。
func (b *boundAdapter[I]) checkChain(raw *pb.MessageChain, prepared bool, reply *pb.AdapterMarkdownReply) (*pb.MessageChain, *errcode.Error) {
	// 1. 在通用结构校验前识别无整链实现的附着片段，统一返回 UNSUPPORTED。
	if !b.chain {
		for _, segment := range raw.GetSegments() {
			if segment.GetReference() != nil || segment.GetButtons() != nil {
				return nil, errcode.Unsupported.New("attached formats require a chain sender")
			}
		}
	}
	if err := validate.AdapterChain(raw); err != nil {
		failure := err.(*validate.Error)
		return nil, errcode.Code(failure.Code).New(failure.Message)
	}

	// 2. 使用冻结描述校验格式与策略，已准备的媒体沿用 Core 的来源检查结果。
	checkFormats := validate.DeclaredFormats
	if prepared {
		checkFormats = validate.AdapterFormats
	}
	if failure := checkFormats(b.formats, raw); failure != nil {
		return nil, errcode.Code(failure.Code).New(failure.Message)
	}

	// 3. 原格式通过策略门禁后再渲染，独立 Markdown 交给同一个 TextSender。
	rendered, err := markdown.RichChain(raw)
	if err != nil {
		return nil, errcode.Unsupported.New(err.Error())
	}
	if reply != nil {
		text, safe := validate.MarkdownReply(b.formats, raw, reply)
		if safe != nil {
			return nil, errcode.Code(safe.Code).New(safe.Message)
		}
		markdown.ReplySegment(rendered, reply.SegmentPath).Data = &pb.Segment_Text{Text: text}
	}
	if rendered != raw {
		if err := validate.AdapterChain(rendered); err != nil {
			failure := err.(*validate.Error)
			return nil, errcode.Code(failure.Code).New(failure.Message)
		}
	}
	return rendered, nil
}

// prepareSegments 递归校验扩展 Schema 并解码类型化载荷，返回尚未执行的顶层发送操作。
// chain 须已通过冻结格式校验；整链 Sender 只准备扩展绑定，其余标准片段交给 SendChain。
func (b *boundAdapter[I]) prepareSegments(chain message.Chain) ([]sendSegment[I], *errcode.Error) {
	operations := make([]sendSegment[I], 0, len(chain))
	for _, segment := range chain {
		if forward, ok := segment.(message.ForwardSegment); ok {
			for _, item := range forward.Items {
				if _, safe := b.prepareSegments(item.Chain); safe != nil {
					return nil, safe
				}
			}
		}

		if extension, ok := segment.(message.ExtensionSegment); ok {
			key := message.FormatKey{Name: extension.Name, Version: extension.Version}
			binding, declared := b.extensions[key]
			if !declared || extension.AdapterID != b.AdapterID() {
				return nil, errcode.Unsupported.Errorf("message format %q version %d is not declared", key.Name, key.Version)
			}
			if err := validate.ExtensionPayload(binding.schema, extension.PayloadJSON); err != nil {
				return nil, errcode.InvalidArgument.Errorf("validate extension %q: %v", extension.Name, err)
			}
			if binding.prepare != nil {
				send, safe := binding.prepare(segment)
				if safe != nil {
					return nil, safe
				}
				operations = append(operations, send)
			}
		} else if !b.chain {
			operations = append(operations, b.standards[segmentKey(segment)](segment))
		}
	}
	return operations, nil
}

// segmentKey 返回可独立发送的标准片段身份；附着格式和扩展由各自分发路径处理。
func segmentKey(segment message.Segment) message.FormatKey {
	switch segment.(type) {
	case message.TextSegment:
		return message.StandardText.Key()
	case message.MentionSegment:
		return message.StandardMention.Key()
	case message.ImageSegment:
		return message.StandardImage.Key()
	case message.VideoSegment:
		return message.StandardVideo.Key()
	case message.VoiceSegment:
		return message.StandardVoice.Key()
	case message.FileSegment:
		return message.StandardFile.Key()
	case message.ForwardSegment:
		return message.StandardForward.Key()
	default:
		return message.FormatKey{}
	}
}
