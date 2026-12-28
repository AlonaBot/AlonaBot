package remote

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter"
	"google.golang.org/protobuf/proto"
)

const eventIDBytes = 16

// event 用实例的可信身份生成带时间和唯一 ID 的 Adapter 事件。
func (p *Process) event(entry *instance, eventType string) *pb.Event {
	id := make([]byte, eventIDBytes)
	rand.Read(id)
	return &pb.Event{EventId: hex.EncodeToString(id), EventType: eventType, SourceKind: pb.EventSourceKind_EVENT_SOURCE_KIND_ADAPTER, OccurredAtUnixMs: time.Now().UnixMilli(), AdapterId: proto.String(p.opt.AdapterID), AdapterInstanceId: proto.String(entry.id), AccountId: proto.String(entry.account)}
}

// deliver 登记入站媒体并投递事件。只修改媒体的 Token，队列满时累加实例丢弃数并返回 ErrQueueFull。
// 调用方持有状态锁。
func (p *Process) deliver(ctx context.Context, entry *instance, ev *pb.Event, emit bool) error {
	seen := make(map[*pb.IncomingMedia]bool)
	if err := entry.definitions.WalkEvent(ev, adapter.ResourceVisitor{Media: func(source *pb.MediaSource) error {
		if incoming := source.GetIncomingRef(); incoming != nil && !seen[incoming] {
			seen[incoming] = true
			incoming.Token = p.opt.RegisterIncoming(entry.registered, incoming)
		}
		return nil
	}}); err != nil {
		return err
	}
	ctx = adapter.WithDefinitions(ctx, entry.definitions)
	// Emit 在入队后即返回，RPC 期限与后续分发无关。已取消的请求仍由 Router 拒绝并计数。
	if emit && ctx.Err() == nil {
		ctx = context.WithoutCancel(ctx)
	}
	err := p.opt.Sink.Deliver(ctx, ev)
	if errors.Is(err, adapter.ErrQueueFull) {
		entry.dropped++
		slog.Warn(fmt.Sprintf("Dropped an event from instance %s of component %s after %d total drops", entry.id, p.opt.PluginID, entry.dropped), "plugin_id", p.opt.PluginID, "instance_id", entry.id, "dropped", entry.dropped)
		return adapter.ErrQueueFull
	}
	return err
}
