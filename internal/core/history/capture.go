package history

import (
	"context"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"google.golang.org/protobuf/proto"
	"time"
)

// sanitize 移除引用副本与临时凭据，保留平台文件标识及不可取状态。
func sanitize(chain *pb.MessageChain) {
	for _, part := range chain.GetSegments() {
		if ref := part.GetReference(); ref != nil {
			ref.Snapshot = nil
		}
		for _, node := range part.GetForward().GetItems() {
			sanitize(node.Chain)
		}
		for _, src := range []*pb.MediaSource{part.GetImage().GetSource(), part.GetVideo().GetSource(), part.GetVoice().GetSource(), part.GetFile().GetSource()} {
			if src == nil || src.GetPlatformFile() != "" {
				continue
			}
			media := src.GetIncomingRef()
			if media == nil {
				media = new(pb.IncomingMedia)
				src.Source = &pb.MediaSource_IncomingRef{IncomingRef: media}
			}
			media.Token = ""
			media.ExpiresAtUnixMs = 0
			media.Readability = pb.MediaReadability_MEDIA_READABILITY_UNSUPPORTED
		}
	}
}

// Receive 提取标准事件中的原消息身份，忽略无关事件。
func (s *Store) Receive(ctx context.Context, e *pb.Event) {
	payload := e.EventPayload
	if e.Target == nil {
		return
	}
	r := &pb.HistoryRecord{TimeUnixMs: e.OccurredAtUnixMs, SenderId: e.Actor.GetExternalUserId(), DisplayName: e.Actor.GetDisplayName(), Source: "incoming"}
	edited := payload.GetMessageEdited()
	if r.TimeUnixMs == 0 {
		r.TimeUnixMs = time.Now().UnixMilli()
	}
	switch {
	case payload.GetMessageCreated() != nil:
		created := payload.GetMessageCreated()
		r.PlatformMessageId = created.PlatformMessageId
		r.Chain = proto.CloneOf(created.Chain)
	case edited != nil:
		r.PlatformMessageId = edited.PlatformMessageId
		r.Chain = proto.CloneOf(edited.Chain)
	case payload.GetMessageDeleted() != nil:
		s.Delete(ctx, e.Target, payload.GetMessageDeleted().PlatformMessageIds)
		return
	default:
		return
	}
	sanitize(r.Chain)
	_ = s.write(ctx, e.Target, []*pb.HistoryRecord{r}, edited != nil, nil)
}

// Delete 将已确认撤回的标识写成墓碑。
func (s *Store) Delete(ctx context.Context, t *pb.Target, ids []string) {
	var records []*pb.HistoryRecord
	for _, id := range ids {
		if id != "" {
			records = append(records, &pb.HistoryRecord{PlatformMessageId: id, Deleted: true})
		}
	}
	if len(records) > 0 {
		_ = s.write(ctx, t, records, false, nil)
	}
}

// Sent 按已接受的物理操作归档，整体成功且无明细时使用完整消息。
func (s *Store) Sent(ctx context.Context, t *pb.Target, chain *pb.MessageChain, result *pb.SendResult, editID, name string) {
	stamp := time.Now().UnixMilli()
	if result.ProviderAcceptedTimeUnixMs != nil {
		stamp = result.GetProviderAcceptedTimeUnixMs()
	}
	var records []*pb.HistoryRecord
	add := func(ids []string, content *pb.MessageChain) {
		if editID != "" {
			ids = []string{editID}
		} else if len(ids) == 0 {
			ids = []string{""}
		}
		copyChain := proto.CloneOf(content)
		sanitize(copyChain)
		for _, id := range ids {
			records = append(records, &pb.HistoryRecord{PlatformMessageId: id, TimeUnixMs: stamp, SenderId: t.AccountId, DisplayName: name, Outgoing: true, Source: "outgoing", Chain: copyChain})
		}
	}
	if len(result.PartResults) == 0 && result.Status == pb.SendStatus_SEND_STATUS_ACCEPTED {
		add(result.PlatformMessageIds, chain)
	}
	for _, part := range result.PartResults {
		if part.Status != pb.PartStatus_PART_STATUS_ACCEPTED {
			continue
		}
		content := new(pb.MessageChain)
		for _, index := range part.SegmentIndexes {
			if int(index) < len(chain.Segments) {
				content.Segments = append(content.Segments, chain.Segments[index])
			}
		}
		if len(content.Segments) == 0 && result.Status == pb.SendStatus_SEND_STATUS_ACCEPTED && len(result.PartResults) == 1 {
			content = chain
		}
		if len(content.Segments) > 0 {
			add(part.PlatformMessageIds, content)
		}
	}
	if len(records) > 0 {
		_ = s.write(ctx, t, records, editID != "", nil)
	}
}
