package message

import (
	"fmt"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
)

// optional 为非零值分配协议可选字段；零值返回 nil。
func optional[T comparable](value T) *T {
	var zero T
	if value == zero {
		return nil
	}
	return &value
}

// timestamp 将非零 Unix 毫秒转换为时间；零值表示平台未提供时间。
func timestamp(ms int64) time.Time {
	if ms == 0 {
		return time.Time{}
	}
	return time.UnixMilli(ms)
}

// milliseconds 将已知时间转换为 Unix 毫秒；未提供时间时返回 0。
func milliseconds(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}

// EncodeChain 转换原生消息链，outbound 为真时省略引用快照。
func EncodeChain(chain Chain, target *pb.Target, outbound bool) (*pb.MessageChain, error) {
	return chainToProto(chain, target, outbound)
}

// chainToProto 按片段原顺序编码消息链；nil 保留为 absent，任一片段失败时不返回部分链。
func chainToProto(c Chain, target *pb.Target, outbound bool) (*pb.MessageChain, error) {
	if c == nil {
		return nil, nil
	}
	out := &pb.MessageChain{}
	for _, s := range c {
		encoded, err := segmentToProto(s, target, outbound)
		if err != nil {
			return nil, err
		}
		out.Segments = append(out.Segments, encoded)
	}
	return out, nil
}

// segmentToProto 将单个原生片段转换为 protobuf，保留构造错误并按出站规则省略快照。
func segmentToProto(s Segment, enclosingTarget *pb.Target, outbound bool) (*pb.Segment, error) {
	if err := Error(s); err != nil {
		return nil, fmt.Errorf("encode message: %w", err)
	}

	out := &pb.Segment{}
	switch v := s.(type) {
	case MarkdownSegment:
		out.Data = &pb.Segment_Markdown{Markdown: &pb.MarkdownSegment{Content: v.Content}}
	case TextSegment:
		out.Data = &pb.Segment_Text{Text: &pb.TextSegment{Text: v.Text, Entities: entitiesToProto(v.Entities), CoreMarkdown: v.coreMarkdown}}
	case ImageSegment:
		src, err := EncodeMedia(v.Source)
		if err != nil {
			return nil, err
		}
		out.Data = &pb.Segment_Image{Image: &pb.ImageSegment{Source: src, Alt: optional(v.Alt), Caption: optional(v.Caption), CaptionEntities: entitiesToProto(v.CaptionEntities)}}
	case VideoSegment:
		if v.Duration < 0 {
			return nil, fmt.Errorf("video duration must not be negative")
		}

		src, err := EncodeMedia(v.Source)
		if err != nil {
			return nil, err
		}
		out.Data = &pb.Segment_Video{Video: &pb.VideoSegment{Source: src, DurationMs: optional(uint64(v.Duration.Milliseconds())), Caption: optional(v.Caption), CaptionEntities: entitiesToProto(v.CaptionEntities)}}
	case VoiceSegment:
		if v.Duration < 0 {
			return nil, fmt.Errorf("voice duration must not be negative")
		}

		src, err := EncodeMedia(v.Source)
		if err != nil {
			return nil, err
		}
		out.Data = &pb.Segment_Voice{Voice: &pb.VoiceSegment{Source: src, DurationMs: optional(uint64(v.Duration.Milliseconds())), Caption: optional(v.Caption), CaptionEntities: entitiesToProto(v.CaptionEntities)}}
	case FileSegment:
		src, err := EncodeMedia(v.Source)
		if err != nil {
			return nil, err
		}
		out.Data = &pb.Segment_File{File: &pb.FileSegment{Source: src, Filename: optional(v.Filename), Mime: optional(v.MIME), Caption: optional(v.Caption), CaptionEntities: entitiesToProto(v.CaptionEntities)}}
	case MentionSegment:
		out.Data = &pb.Segment_Mention{Mention: &pb.MentionSegment{ExternalUserId: v.ExternalUserID, Display: optional(v.Display)}}
	case ReferenceSegment:
		target, id, err := RefToProto(v.Ref)
		if err != nil {
			return nil, err
		}

		// 仅对原先省略目标且句柄未改动的引用恢复省略，跨目标发送仍保留原会话和实例。
		if v.ref == v.Ref && SessionFromProto(target) == SessionFromProto(enclosingTarget) {
			target = nil
		} else if target.AdapterInstanceId == enclosingTarget.GetAdapterInstanceId() {
			target.AdapterId = enclosingTarget.GetAdapterId()
			target.AccountId = enclosingTarget.GetAccountId()
		}
		reference := &pb.ReferenceSegment{Target: target, OriginalPlatformMessageId: id}
		if !outbound && v.Snapshot != nil {
			snapshot, err := forwardItemToProto(*v.Snapshot, enclosingTarget, false)
			if err != nil {
				return nil, err
			}
			reference.Snapshot = snapshot
		}
		out.Data = &pb.Segment_Reference{Reference: reference}
	case ButtonsSegment:
		b := &pb.ButtonsSegment{}
		for _, row := range v.Rows {
			r := &pb.ButtonRow{}
			for _, button := range row {
				if err := ButtonError(button); err != nil {
					return nil, fmt.Errorf("encode message: %w", err)
				}
				r.Buttons = append(r.Buttons, &pb.Button{ActionId: button.ActionID, Label: button.Label, Value: optional(button.Value), CoreToken: optional(button.CoreToken), Url: optional(button.URL)})
			}
			b.Rows = append(b.Rows, r)
		}
		out.Data = &pb.Segment_Buttons{Buttons: b}
	case ExtensionSegment:
		out.Data = &pb.Segment_Extension{Extension: &pb.ExtensionSegment{AdapterId: v.AdapterID, Name: v.Name, Version: v.Version, PayloadJson: v.PayloadJSON}}
	case ForwardSegment:
		f := &pb.ForwardSegment{PlatformForwardId: optional(v.PlatformForwardID)}
		for _, item := range v.Items {
			next, err := forwardItemToProto(item, enclosingTarget, outbound)
			if err != nil {
				return nil, err
			}
			f.Items = append(f.Items, next)
		}
		out.Data = &pb.Segment_Forward{Forward: f}
	default:
		return nil, fmt.Errorf("missing message segment")
	}

	return out, nil
}

// forwardItemToProto 递归编码转发节点，并复制可选来源和时间；内部链失败时返回 nil 和错误。
func forwardItemToProto(item ForwardItem, target *pb.Target, outbound bool) (*pb.ForwardItem, error) {
	chain, err := chainToProto(item.Chain, target, outbound)
	if err != nil {
		return nil, err
	}
	next := &pb.ForwardItem{Chain: chain, PlatformMessageId: optional(item.PlatformMessageID), OccurredAtUnixMs: milliseconds(item.OccurredAt)}
	if item.Source != nil {
		next.Source = &pb.ForwardSource{DisplayName: optional(item.Source.DisplayName), ExternalUserId: optional(item.Source.ExternalUserID)}
	}
	return next, nil
}

// EncodeMedia 转换恰好指定一种来源的原生媒体。
func EncodeMedia(s MediaSource) (*pb.MediaSource, error) {
	// 1. 统计实际设置的来源，保留原生结构中的 MIME 元数据。
	count := 0
	out := &pb.MediaSource{Mime: s.MIME}
	if s.PlatformFile != "" {
		count++
		out.Source = &pb.MediaSource_PlatformFile{PlatformFile: s.PlatformFile}
	}
	if s.MediaRef != "" {
		count++
		out.Source = &pb.MediaSource_MediaRef{MediaRef: s.MediaRef}
	}
	if s.Incoming != nil {
		count++
		out.Source = &pb.MediaSource_IncomingRef{IncomingRef: incomingToProto(s.Incoming)}
	}
	if s.HTTPSURL != "" {
		count++
		out.Source = &pb.MediaSource_HttpsUrl{HttpsUrl: s.HTTPSURL}
	}
	if s.InlineBase64 != "" {
		count++
		out.Source = &pb.MediaSource_InlineBase64{InlineBase64: s.InlineBase64}
	}

	// 2. 多个来源会丢弃 oneof 中较早的字段，应在转换边界直接拒绝。
	if count != 1 {
		return nil, fmt.Errorf("media source must have exactly one source")
	}
	return out, nil
}

// DecodeMedia 保留协议来源和可信 MIME。
func DecodeMedia(s *pb.MediaSource) MediaSource {
	if s == nil {
		return MediaSource{}
	}
	return MediaSource{MIME: s.GetMime(), MediaRef: s.GetMediaRef(), Incoming: incomingFromProto(s.GetIncomingRef()), HTTPSURL: s.GetHttpsUrl(), InlineBase64: s.GetInlineBase64(), PlatformFile: s.GetPlatformFile()}
}

// incomingFromProto 复制入站来源的 token、元数据和可读状态，缺少来源时返回 nil。
func incomingFromProto(m *pb.IncomingMedia) *IncomingMedia {
	if m == nil {
		return nil
	}
	return &IncomingMedia{Token: m.Token, Size: m.GetSize(), MIME: m.GetMime(), Readability: Readability(m.Readability), ExpiresAt: timestamp(m.ExpiresAtUnixMs)}
}

// incomingToProto 将非 nil 入站来源及可用元数据复制到协议结构。
func incomingToProto(m *IncomingMedia) *pb.IncomingMedia {
	return &pb.IncomingMedia{Token: m.Token, Size: optional(m.Size), Mime: optional(m.MIME), Readability: pb.MediaReadability(m.Readability), ExpiresAtUnixMs: milliseconds(m.ExpiresAt)}
}

func entitiesToProto(entities []TextEntity) []*pb.TextEntity {
	var out []*pb.TextEntity
	for _, e := range entities {
		out = append(out, &pb.TextEntity{Type: pb.EntityType(e.Type), OffsetUtf16: e.OffsetUTF16, LengthUtf16: e.LengthUTF16, Url: optional(e.URL), Language: optional(e.Language), ExternalUserId: optional(e.ExternalUserID)})
	}
	return out
}

func entitiesFromProto(entities []*pb.TextEntity) []TextEntity {
	var out []TextEntity
	for _, e := range entities {
		out = append(out, TextEntity{Type: EntityType(e.Type), OffsetUTF16: e.OffsetUtf16, LengthUTF16: e.LengthUtf16, URL: e.GetUrl(), Language: e.GetLanguage(), ExternalUserID: e.GetExternalUserId()})
	}
	return out
}

// DecodeImage 转换命令中的 image 参数。
func DecodeImage(p *pb.ImageSegment) *ImageSegment {
	if p == nil {
		return nil
	}
	return &ImageSegment{Source: DecodeMedia(p.Source), Alt: p.GetAlt(), Caption: p.GetCaption(), CaptionEntities: entitiesFromProto(p.CaptionEntities)}
}

// DecodeChain 转换全部原生片段，省略目标的引用继承所属目标。
func DecodeChain(c *pb.MessageChain, enclosingTarget *pb.Target) Chain {
	if c == nil {
		return nil
	}
	out := make(Chain, 0, len(c.Segments))
	for _, s := range c.Segments {
		switch v := s.Data.(type) {
		case *pb.Segment_Markdown:
			out = append(out, Markdown(v.Markdown.GetContent()))
		case *pb.Segment_Text:
			out = append(out, TextSegment{Text: v.Text.Text, Entities: entitiesFromProto(v.Text.Entities), MarkdownOrigin: MarkdownOrigin{coreMarkdown: v.Text.GetCoreMarkdown()}})
		case *pb.Segment_Image:
			out = append(out, *DecodeImage(v.Image))
		case *pb.Segment_Video:
			out = append(out, VideoSegment{Source: DecodeMedia(v.Video.Source), Duration: time.Duration(v.Video.GetDurationMs()) * time.Millisecond, Caption: v.Video.GetCaption(), CaptionEntities: entitiesFromProto(v.Video.CaptionEntities)})
		case *pb.Segment_Voice:
			out = append(out, VoiceSegment{Source: DecodeMedia(v.Voice.Source), Duration: time.Duration(v.Voice.GetDurationMs()) * time.Millisecond, Caption: v.Voice.GetCaption(), CaptionEntities: entitiesFromProto(v.Voice.CaptionEntities)})
		case *pb.Segment_File:
			out = append(out, FileSegment{Source: DecodeMedia(v.File.Source), Filename: v.File.GetFilename(), MIME: v.File.GetMime(), Caption: v.File.GetCaption(), CaptionEntities: entitiesFromProto(v.File.CaptionEntities)})
		case *pb.Segment_Mention:
			out = append(out, MentionSegment{ExternalUserID: v.Mention.ExternalUserId, Display: v.Mention.GetDisplay()})
		case *pb.Segment_Reference:
			target := v.Reference.Target
			if target == nil {
				target = enclosingTarget
			}
			reference := ReferenceSegment{Ref: Ref(SessionFromProto(target), v.Reference.OriginalPlatformMessageId)}
			if snapshot := v.Reference.GetSnapshot(); snapshot != nil {
				reference.Snapshot = new(forwardItemFromProto(snapshot, target))
			}
			if v.Reference.Target == nil {
				reference.ref = reference.Ref
			}
			out = append(out, reference)
		case *pb.Segment_Buttons:
			buttons := ButtonsSegment{}
			for _, row := range v.Buttons.Rows {
				var r []Button
				for _, b := range row.Buttons {
					r = append(r, Button{ActionID: b.ActionId, Label: b.Label, Value: b.GetValue(), CoreToken: b.GetCoreToken(), URL: b.GetUrl()})
				}
				buttons.Rows = append(buttons.Rows, r)
			}
			out = append(out, buttons)
		case *pb.Segment_Extension:
			out = append(out, ExtensionSegment{AdapterID: v.Extension.AdapterId, Name: v.Extension.Name, Version: v.Extension.Version, PayloadJSON: v.Extension.PayloadJson})
		case *pb.Segment_Forward:
			f := ForwardSegment{PlatformForwardID: v.Forward.GetPlatformForwardId()}
			for _, item := range v.Forward.Items {
				f.Items = append(f.Items, forwardItemFromProto(item, enclosingTarget))
			}
			out = append(out, f)
		}
	}
	return out
}

// forwardItemFromProto 恢复转发节点、可选来源和时间；内部链引用沿 target 补齐会话。
func forwardItemFromProto(item *pb.ForwardItem, target *pb.Target) ForwardItem {
	next := ForwardItem{Chain: DecodeChain(item.GetChain(), target), PlatformMessageID: item.GetPlatformMessageId(), OccurredAt: timestamp(item.GetOccurredAtUnixMs())}
	if item.GetSource() != nil {
		next.Source = &ForwardSource{DisplayName: item.Source.GetDisplayName(), ExternalUserID: item.Source.GetExternalUserId()}
	}
	return next
}

// SessionFromProto 拼接目标的实例与会话。账号级目标没有会话。
func SessionFromProto(t *pb.Target) string {
	if t.GetChatId() == "" {
		return ""
	}
	sid := t.GetAdapterInstanceId() + ":" + sessionEscape.Replace(t.GetChatId())
	if t.GetThreadId() != "" {
		sid += "#" + sessionEscape.Replace(t.GetThreadId())
	}
	return sid
}

// RefToProto 解析消息句柄的实例、类型化聊天 ID 和平台消息 ID。
func RefToProto(ref string) (*pb.Target, string, error) {
	sid, id, err := ParseRef(ref)
	if err != nil {
		return nil, "", err
	}
	instance, chatType, chatID, threadID, err := ParseSID(sid)
	if err != nil {
		return nil, "", err
	}
	return &pb.Target{AdapterInstanceId: instance, ChatId: chatTypes[chatType] + ":" + chatID, ThreadId: optional(threadID)}, id, nil
}
