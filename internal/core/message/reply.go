package message

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"google.golang.org/protobuf/proto"
	"gorm.io/gorm"
)

type replyKey struct {
	adapter, instance, account, chat, thread, message string
	threadPresent                                     bool
}

type replyDecoration struct {
	mention *pb.MentionSegment
	prefix  string
}

type replySession struct {
	active bool // 非零大小的 Session 标记；Release 后迟到回执不再发布。
}

// SetReply 注入按可信会话读取平台回复设置的入口；nil 关闭回复处理。
func (s *Service) SetReply(resolve func(context.Context, *pb.Target) (settings.Reply, error)) {
	s.replyMu.Lock()
	defer s.replyMu.Unlock()
	s.resolveReply = resolve
}

// Release 删除本次 Caller Session 的首条回执关联。
func (s *Service) Release(c router.Caller) error {
	s.replyMu.Lock()
	defer s.replyMu.Unlock()
	delete(s.replySessions, c)
	return s.deleteReplies(c)
}

// messageReplyKey 由完整目标和平台消息 ID 组成回复索引，保留话题字段的存在性。
func messageReplyKey(target *pb.Target, id string) replyKey {
	return replyKey{target.GetAdapterId(), target.GetAdapterInstanceId(), target.GetAccountId(), target.GetChatId(), target.GetThreadId(), id, target.ThreadId != nil}
}

// replyRoot 仅为与可信 Adapter 原消息完整目标一致的发送返回路由根。
func replyRoot(inv *router.Invocation, target *pb.Target) *router.Invocation {
	if inv == nil || inv.Root == nil {
		return nil
	}
	root := inv.Root
	// 入站路由和 PreEvent 保留原消息；后台调用没有可信消息来源。
	if root.RouteID == "" || root.Event.GetEventType() != "message.created" || root.Event.GetSourceKind() != pb.EventSourceKind_EVENT_SOURCE_KIND_ADAPTER || !proto.Equal(root.DefaultTarget, target) || !proto.Equal(root.Event.GetTarget(), target) {
		return nil
	}
	return root
}

// prepareReply 按发送请求修饰已渲染消息，返回原片段映射和供编辑使用的修饰。
// 只有明确使用管理员配置的请求占用可信消息根的首条资格。
func (s *Service) prepareReply(ctx context.Context, caller router.Caller, inv *router.Invocation, target *pb.Target, instance adapter.Instance, request *pb.SendRequest) (*pb.MessageChain, replyDecoration, *replySession, replySources, error) {
	// 1. 确定修饰的消息来源；直接发送不读取配置或占用首条资格。
	chain := request.Chain
	root := replyRoot(inv, target)
	configured := request.ReplyConfig && root != nil
	manual := request.Mention || request.Quote || request.Prefix != "" || request.ForwardThreshold != 0
	if !configured && !manual {
		return chain, replyDecoration{}, nil, nil, nil
	}
	var source *pb.Event
	if root != nil {
		source = root.Event
	} else if inv != nil {
		source = inv.Event
	}
	actor := source.GetActor()
	messageID := replyMessageID(source)

	// 2. 固定 Session 标记；读取配置后复核，以排除已释放 Session 的迟到结果。
	s.replyMu.Lock()
	resolve := s.resolveReply
	configured = configured && resolve != nil
	if !configured && !manual {
		s.replyMu.Unlock()
		return chain, replyDecoration{}, nil, nil, nil
	}
	if s.replySessions == nil {
		s.replySessions = make(map[router.Caller]*replySession)
	}
	session := s.replySessions[caller]
	if session == nil {
		session = &replySession{active: true}
		s.replySessions[caller] = session
	}
	s.replyMu.Unlock()
	var reply settings.Reply
	if configured {
		var err error
		reply, err = resolve(ctx, target)
		if err != nil {
			return nil, replyDecoration{}, nil, nil, err
		}
	}

	// 3. 复核 Session，只校验本次生效的显式修饰，校验通过后占用首条资格。
	s.replyMu.Lock()
	if s.replySessions[caller] != session {
		s.replyMu.Unlock()
		return chain, replyDecoration{}, nil, nil, nil
	}
	_, claimed := s.replyRoots[root]
	first := configured && !claimed
	explicit := !configured || first
	if explicit && (request.Mention && actor == nil || request.Quote && messageID == "") {
		s.replyMu.Unlock()
		return nil, replyDecoration{}, nil, nil, &wire.CallError{ErrorInfo: &pb.ErrorInfo{
			Code: pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, SafeMessage: "mention or quote requires the original message",
		}}
	}
	if first {
		if s.replyRoots == nil {
			s.replyRoots = make(map[*router.Invocation]struct{})
		}
		s.replyRoots[root] = struct{}{}
	} else if configured {
		reply.MentionSender, reply.Quote, reply.Prefix = false, false, ""
	}
	s.replyMu.Unlock()
	if first {
		root.AfterFinished(func() {
			s.replyMu.Lock()
			delete(s.replyRoots, root)
			s.replyMu.Unlock()
		})
	}

	// 4. 应用本次修饰和原下标映射；正文超限时放弃前缀和提及。
	mention := reply.MentionSender && source.GetChatType() == pb.ChatType_CHAT_TYPE_GROUP
	quote := reply.Quote
	if explicit {
		if request.Prefix != "" {
			reply.Prefix = request.Prefix
		}
		mention = mention || request.Mention
		quote = quote || request.Quote
	}
	var decoration replyDecoration
	sources := newReplySources(chain)
	if mention || quote || reply.Prefix != "" {
		decoration.prefix = reply.Prefix
		if mention && actor != nil && !mentionsUser(chain, actor.GetExternalUserId()) {
			display := actor.GetDisplayName()
			if display == "" {
				display = actor.GetExternalUserId()
			}
			decoration.mention = &pb.MentionSegment{ExternalUserId: actor.GetExternalUserId(), Display: proto.String(display)}
		}
		modified := proto.CloneOf(chain)
		modifiedSources := slices.Clone(sources)
		index := applyReplyPrefix(modified, decoration.prefix)
		if index >= 0 {
			modifiedSources = modifiedSources.insert(index)
		}
		if decoration.mention != nil {
			modifiedSources = modifiedSources.insert(0)
			modified.Segments = append([]*pb.Segment{{Data: &pb.Segment_Mention{Mention: proto.CloneOf(decoration.mention)}}}, modified.Segments...)
		}
		tooLong := replyTooLong(instance, modified)
		if !tooLong {
			// 修饰先通过 Markdown 自身的策略，自动转发只计入实际保留的前缀。
			var description *pb.MessageDescription
			if describer, ok := instance.(adapter.MessageDescriber); ok {
				var safe *pb.ErrorInfo
				description, safe = describer.DescribeMessage(ctx)
				if safe != nil {
					return nil, replyDecoration{}, nil, nil, &wire.CallError{ErrorInfo: safe}
				}
			}
			var markdownPolicy pb.MessageDescription
			for _, format := range description.GetFormats() {
				if format.Name == "markdown" {
					markdownPolicy.Formats = append(markdownPolicy.Formats, format)
				}
			}
			if safe := checkDeclaredFormats(&markdownPolicy, modified); safe != nil {
				if safe.Code != pb.ErrorCode_ERROR_CODE_UNSUPPORTED {
					return nil, replyDecoration{}, nil, nil, &wire.CallError{ErrorInfo: safe}
				}
				tooLong = true
			}
		}
		if tooLong {
			decoration = replyDecoration{}
		} else {
			chain = modified
			sources = modifiedSources
		}
		if quote && !hasReference(chain) {
			sources = sources.insert(0)
			chain.Segments = append([]*pb.Segment{{Data: &pb.Segment_Reference{Reference: &pb.ReferenceSegment{OriginalPlatformMessageId: messageID, Target: proto.CloneOf(target)}}}}, chain.Segments...)
		}
	}
	if decoration.mention == nil && decoration.prefix == "" {
		session = nil
	}

	// 5. 超过转发阈值时，把被封装的原片段来源合并到唯一顶层片段。
	threshold := request.ForwardThreshold
	if threshold == 0 {
		threshold = int64(reply.ForwardThreshold)
	}
	if threshold > 0 && supportsReplyForward(instance) {
		var count int64
		for _, segment := range chain.Segments {
			count += int64(utf8.RuneCountInString(segment.GetText().GetText()))
		}
		if count > threshold {
			sources = sources.forward()
			chain = &pb.MessageChain{Segments: []*pb.Segment{{Data: &pb.Segment_Forward{Forward: &pb.ForwardSegment{Items: []*pb.ForwardItem{{Source: &pb.ForwardSource{ExternalUserId: proto.String(target.GetAccountId())}, Chain: chain}}}}}}}
		}
	}
	return chain, decoration, session, sources, nil
}

// replyMessageID 读取触发消息的标识，供显式引用和管理员的自动引用共用。
func replyMessageID(event *pb.Event) string {
	payload := event.GetEventPayload()
	if edited := payload.GetMessageEdited(); edited != nil {
		return edited.GetPlatformMessageId()
	}
	return payload.GetMessageCreated().GetPlatformMessageId()
}

// applyReplyPrefix 在 chain 的首个文本添加 prefix 并平移实体，必要时插入独立文本片段。
// chain 须已渲染通用 Markdown；返回新增片段的位置，只改已有文本或 prefix 为空时返回 -1。
func applyReplyPrefix(chain *pb.MessageChain, prefix string) int {
	if prefix == "" {
		return -1
	}

	for i, segment := range chain.Segments {
		text := segment.GetText()
		if text.GetFormat() == pb.TextFormat_TEXT_FORMAT_MARKDOWN {
			// 平台原生 Markdown 的前缀独立发送。
			chain.Segments = slices.Insert(chain.Segments, i, &pb.Segment{Data: &pb.Segment_Text{Text: &pb.TextSegment{Text: prefix}}})
			return i
		}
		if text != nil {
			text.Text = prefix + text.Text
			shiftEntities(text, uint32(utf16Units(prefix)))
			return -1
		}
	}
	chain.Segments = append([]*pb.Segment{{Data: &pb.Segment_Text{Text: &pb.TextSegment{Text: prefix}}}}, chain.Segments...)
	return 0
}

// shiftEntities 以 UTF-16 单元移动所有实体的起点并保留长度。
func shiftEntities(text *pb.TextSegment, units uint32) {
	for _, entity := range text.Entities {
		entity.OffsetUtf16 += units
	}
}

// utf16Units 计算平台文字实体偏移使用的 UTF-16 单元数。
func utf16Units(text string) int {
	n := 0
	for _, r := range text {
		n += utf16.RuneLen(r)
	}
	return n
}

// mentionsUser 查找指向指定用户的提及片段或文字实体。
func mentionsUser(chain *pb.MessageChain, id string) bool {
	for _, segment := range chain.GetSegments() {
		if mention := segment.GetMention(); mention != nil && mention.GetExternalUserId() == id {
			return true
		}
		for _, entity := range segment.GetText().GetEntities() {
			if entity.GetType() == pb.EntityType_ENTITY_TYPE_TEXT_MENTION && entity.GetExternalUserId() == id {
				return true
			}
		}
	}
	return false
}

// hasReference 判断消息链是否已有引用片段。
func hasReference(chain *pb.MessageChain) bool {
	for _, segment := range chain.Segments {
		if segment.GetReference() != nil {
			return true
		}
	}
	return false
}

// replyTooLong 按实例 message.send 的既有计量单位核对文本和自动提及，通用 Markdown 留给专属策略。
func replyTooLong(instance adapter.Instance, chain *pb.MessageChain) bool {
	for _, capability := range instance.Capabilities() {
		if capability.GetName() != "message.send" || !capability.GetSupported() || capability.GetTextLimit() == nil {
			continue
		}
		limit := capability.TextLimit

		var length uint64
		for _, segment := range chain.Segments {
			if segment.GetMarkdown() != nil || segment.GetText().GetCoreMarkdown() {
				continue // 通用 Markdown 的修饰和正文按其专属策略复检。
			}
			text := segment.GetText().GetText()
			if mention := segment.GetMention(); mention != nil {
				text = mention.GetDisplay()
				if text == "" {
					text = mention.GetExternalUserId()
				}
			}

			switch limit.Unit {
			case pb.TextUnit_TEXT_UNIT_UTF16_CODE_UNITS:
				length += uint64(utf16Units(text))
			case pb.TextUnit_TEXT_UNIT_UNICODE_CODE_POINTS:
				length += uint64(utf8.RuneCountInString(text))
			case pb.TextUnit_TEXT_UNIT_BYTES:
				length += uint64(len(text))
			}
		}
		return length > limit.Max
	}
	return false
}

// supportsReplyForward 查询实例是否声明支持合并转发。
func supportsReplyForward(instance adapter.Instance) bool {
	for _, capability := range instance.Capabilities() {
		if capability.GetName() == forwardCapability && capability.GetSupported() {
			return true
		}
	}
	return false
}

// rememberReply 按主平台 ID 的已接受片段保存实际保留的前缀和提及，供同 Session 后续编辑恢复。
// 部分成功仍可提供可编辑 ID；result 和 chain 保持原值，持久化错误完整返回。
func (s *Service) rememberReply(caller router.Caller, session *replySession, target *pb.Target, chain *pb.MessageChain, result *pb.SendResult, decoration replyDecoration) error {
	// 1. 找到本 Session 可关联的主平台消息 ID；没有该 ID 时跳过记账。
	if session == nil {
		return nil
	}
	id := result.GetPrimaryPlatformMessageId()
	if id == "" && len(result.GetPlatformMessageIds()) > 0 {
		id = result.PlatformMessageIds[0]
	}
	if id == "" {
		return nil
	}

	// 2. 从平台回执选出这个 ID 已接受的片段；单条转发的回执映射到其首条内层消息。
	confirmed := make(map[uint32]bool)
	for _, part := range result.GetPartResults() {
		if part.GetStatus() == pb.PartStatus_PART_STATUS_ACCEPTED && slices.Contains(part.GetPlatformMessageIds(), id) {
			for _, index := range part.GetSegmentIndexes() {
				confirmed[index] = true
			}
		}
	}

	if len(chain.Segments) == 1 && chain.Segments[0].GetForward() != nil {
		accepted := confirmed[0]
		chain = chain.Segments[0].GetForward().GetItems()[0].GetChain()
		clear(confirmed)
		if accepted {
			for i := range chain.Segments {
				confirmed[uint32(i)] = true
			}
		}
	}

	// 3. 从已接受片段恢复实际呈现的提及与前缀，供编辑复用。
	if decoration.mention != nil {
		id := decoration.mention.GetExternalUserId()
		decoration.mention = nil
		for i, segment := range chain.GetSegments() {
			if !confirmed[uint32(i)] {
				continue
			}
			if mention := segment.GetMention(); mention != nil && mention.GetExternalUserId() == id {
				decoration.mention = proto.CloneOf(mention)
				if decoration.mention.GetDisplay() == "" {
					decoration.mention.Display = proto.String(id)
				}
				break
			}
			for _, entity := range segment.GetText().GetEntities() {
				if entity.GetType() == pb.EntityType_ENTITY_TYPE_TEXT_MENTION && entity.GetExternalUserId() == id {
					units := utf16.Encode([]rune(segment.GetText().GetText()))
					display := string(utf16.Decode(units[entity.OffsetUtf16 : entity.OffsetUtf16+entity.LengthUtf16]))
					decoration.mention = &pb.MentionSegment{ExternalUserId: id, Display: proto.String(display)}
					break
				}
			}
		}
	}

	prefix := decoration.prefix
	decoration.prefix = ""
	for i, segment := range chain.GetSegments() {
		if text := segment.GetText(); text != nil {
			leadingBytes, _ := replyMentionEnd(text, decoration.mention)
			if confirmed[uint32(i)] && strings.HasPrefix(text.Text[leadingBytes:], prefix) {
				decoration.prefix = prefix
				break
			}
		}
	}

	if decoration.mention == nil && decoration.prefix == "" {
		return nil
	}

	// 4. 编码修饰快照，确认 Session 仍有效后写入关联库。
	row := storedReplyKey(caller, messageReplyKey(target, id))
	row.Prefix = decoration.prefix
	if decoration.mention != nil {
		var err error
		row.Mention, err = proto.Marshal(decoration.mention)
		if err != nil {
			return fmt.Errorf("encode reply mention: %w", err)
		}
	}

	s.replyMu.Lock()
	defer s.replyMu.Unlock()
	if s.replySessions[caller] == session {
		return s.saveReply(&row)
	}
	return nil
}

// replyMentionEnd 定位合并进 text 开头的自动提及，分别返回 UTF-8 字节与 UTF-16 码元边界。
func replyMentionEnd(text *pb.TextSegment, mention *pb.MentionSegment) (int, uint32) {
	if mention != nil && strings.HasPrefix(text.Text, mention.GetDisplay()) {
		for _, entity := range text.Entities {
			if entity.GetType() == pb.EntityType_ENTITY_TYPE_TEXT_MENTION && entity.GetExternalUserId() == mention.GetExternalUserId() && entity.OffsetUtf16 == 0 && entity.LengthUtf16 == uint32(utf16Units(mention.GetDisplay())) {
				return len(mention.GetDisplay()), entity.LengthUtf16
			}
		}
	}
	return 0, 0
}

// preserveReply 为编辑消息恢复该 Session 保存的提及和前缀，有修饰时返回链副本。
func (s *Service) preserveReply(caller router.Caller, target *pb.Target, id string, chain *pb.MessageChain, instance adapter.Instance) (*pb.MessageChain, *pb.ErrorInfo) {
	// 1. 在 Session 锁内读取并解码原消息的修饰；没有已保存修饰时沿用输入链。
	s.replyMu.Lock()
	var decoration replyDecoration
	if session := s.replySessions[caller]; session != nil {
		row := storedReplyKey(caller, messageReplyKey(target, id))
		if s.replyDB == nil {
			s.replyMu.Unlock()
			return nil, &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INTERNAL, SafeMessage: "reply database is not open"}
		}
		err := s.replyDB.Where(&row).Take(&row).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			s.replyMu.Unlock()
			return nil, &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INTERNAL, SafeMessage: "read reply decoration: " + err.Error()}
		}
		if err == nil {
			decoration.prefix = row.Prefix
			if len(row.Mention) > 0 {
				decoration.mention = &pb.MentionSegment{}
				if err := proto.Unmarshal(row.Mention, decoration.mention); err != nil {
					s.replyMu.Unlock()
					return nil, &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INTERNAL, SafeMessage: "decode reply mention: " + err.Error()}
				}
			}
		}
	}
	s.replyMu.Unlock()

	if decoration.mention == nil && decoration.prefix == "" {
		return chain, nil
	}

	// 2. 在首条文本的副本上恢复前缀和提及，保持 UTF-16 实体位置与新正文一致。
	modified := proto.CloneOf(chain)
	var text *pb.TextSegment
	for _, segment := range modified.Segments {
		if segment.GetText() != nil {
			text = segment.GetText()
			break
		}
	}

	// 编辑只接受一个 text；已有开头的自动提及单独定位，避免把前缀叠到它之前。
	leadingBytes, leadingUnits := replyMentionEnd(text, decoration.mention)
	if decoration.prefix != "" && !strings.HasPrefix(text.Text[leadingBytes:], decoration.prefix) {
		text.Text = text.Text[:leadingBytes] + decoration.prefix + text.Text[leadingBytes:]
		for _, entity := range text.Entities {
			if entity.OffsetUtf16 >= leadingUnits {
				entity.OffsetUtf16 += uint32(utf16Units(decoration.prefix))
			} else if entity.OffsetUtf16+entity.LengthUtf16 > leadingUnits {
				entity.LengthUtf16 += uint32(utf16Units(decoration.prefix))
			}
		}
	}

	if mention := decoration.mention; mention != nil && !mentionsUser(modified, mention.GetExternalUserId()) {
		if text.GetFormat() == pb.TextFormat_TEXT_FORMAT_MARKDOWN {
			return nil, &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_UNSUPPORTED, SafeMessage: "automatic reply mention cannot be combined with markdown editing"}
		}
		text.Format = nil // plain 与 entities 表达相同文本，格式字段和实体按契约互斥。
		units := uint32(utf16Units(mention.GetDisplay()))
		text.Text = mention.GetDisplay() + text.Text
		shiftEntities(text, units)
		text.Entities = append([]*pb.TextEntity{{Type: pb.EntityType_ENTITY_TYPE_TEXT_MENTION, LengthUtf16: units, ExternalUserId: proto.String(mention.GetExternalUserId())}}, text.Entities...)
	}

	// 3. 按平台限长及 Markdown 编辑约束返回修饰结果，超长时回退到输入链。
	if replyTooLong(instance, modified) {
		return chain, nil
	}
	if decoration.prefix != "" && text.GetFormat() == pb.TextFormat_TEXT_FORMAT_MARKDOWN {
		return nil, &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_UNSUPPORTED, SafeMessage: "automatic reply prefix cannot be combined with markdown editing"}
	}
	return modified, nil
}
