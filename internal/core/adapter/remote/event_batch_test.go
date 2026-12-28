//go:build unix

package remote_test

import (
	"context"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter/remote"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/supervisor"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"google.golang.org/protobuf/proto"
)

// TestRemoteEventBatch 在子进程 Adapter 和真实状态库上核对批次、游标与逐项接纳的协议契约。
// 接纳探针只拒绝特定事件，用来检验容量不足时不会回滚或中断后续事件。
func TestRemoteEventBatch(t *testing.T) {
	// 1. 固定唯一拒绝项与真实会话身份，记录测试请求实际使用的启动代次。
	ctx := t.Context()
	store, spec, _ := setup(t)
	registry := adapter.NewRegistry()
	sink := &eventSink{rejectMessageID: "full"}
	process := remote.New(remote.Options{AdapterID: "loop", PluginID: spec.PluginID, Store: store.Chat, Registry: registry, Sink: sink, Menus: sink, RegisterIncoming: openMediaStore(t).RegisterIncoming})
	mux := router.NewMux()
	bindAdapterServices(mux, process)
	caller := router.NewCaller(spec.PluginID, spec.GenerationID)
	service := mux.For(caller)
	var generation atomic.Uint64
	spec.Handler = func(ctx context.Context, request *wire.Inbound) wire.Response {
		if request.Target == wire.ServiceCoreAdapterDeliver {
			var update pb.AdapterDeliverRequest
			if err := proto.Unmarshal(request.Payload.Bytes, &update); err != nil {
				t.Error(err)
			}
			generation.Store(update.InstanceGeneration)
		}
		return service(ctx, request)
	}
	running, err := supervisor.Launch(ctx, store.Component, spec)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if stopped := running.Stop(time.Now(), pb.StopReason_STOP_REASON_DISABLE); stopped.Err != nil {
			t.Error(stopped.Err)
		}
	})
	if err := process.Bind(ctx, running.Instance, caller); err != nil {
		t.Fatal(err)
	}
	// id 标识批量入站测试的实例，使游标和事件都归于同一账号。
	const id = "batch"
	if err := process.StartInstance(ctx, id, []byte(`{"account":"bot"}`)); err != nil {
		t.Fatal(err)
	}
	instance, ok := registry.Get(id)
	if !ok {
		t.Fatal("started instance was not registered")
	}
	target := &pb.Target{AdapterId: "loop", AdapterInstanceId: id, AccountId: instance.AccountID(), ChatId: "group:updates"}

	// 2. 逐批验证原序、无效事件不产生副作用，以及缺省与显式空游标的区别。
	for _, check := range []struct {
		text   string
		cursor string
		queued []string
	}{
		{"batch-valid", "committed", []string{"first", "last"}},
		{"batch-invalid", "committed", nil},
		{"batch-no-cursor", "committed", []string{"first", "last"}},
		{"batch-clear", "", []string{"first", "last"}},
	} {
		t.Run(check.text, func(t *testing.T) {
			before := len(sink.snapshot())
			_, safe := instance.Send(ctx, target, &pb.MessageChain{Segments: []*pb.Segment{{Data: &pb.Segment_Text{Text: &pb.TextSegment{Text: check.text}}}}})
			if check.queued == nil {
				if safe.GetCode() != pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT || !strings.Contains(safe.GetSafeMessage(), "event 1") {
					t.Fatalf("invalid update was not rejected with index: %v", safe)
				}
			} else if safe != nil {
				t.Fatal(safe)
			}
			var queued []string
			for _, event := range sink.snapshot()[before:] {
				queued = append(queued, event.GetEventPayload().GetMessageCreated().GetPlatformMessageId())
			}
			if !slices.Equal(queued, check.queued) {
				t.Fatalf("queued messages = %v, want %v", queued, check.queued)
			}
			cursor, err := store.Chat.AdapterCursor(ctx, id)
			if err != nil || string(cursor) != check.cursor {
				t.Fatalf("cursor = %q, %v; want %q", cursor, err, check.cursor)
			}
		})
	}

	// 3. 在同一 Session 内停止再启动。旧代次的游标和故障报告不能落给新实例。
	old := generation.Load()
	if old == 0 {
		t.Fatal("delivery did not carry the old instance generation")
	}
	if err := process.StopInstance(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err := process.StartInstance(ctx, id, []byte(`{"account":"bot"}`)); err != nil {
		t.Fatal(err)
	}
	for method, body := range map[string]proto.Message{
		wire.ServiceCoreAdapterCursor: &pb.AdapterCursorRequest{InstanceId: id, InstanceGeneration: old, Cursor: []byte("stale")},
		wire.ServiceCoreAdapterStatus: &pb.AdapterStatusRequest{InstanceId: id, InstanceGeneration: old, State: pb.AdapterInstanceState_ADAPTER_INSTANCE_STATE_FAILED},
	} {
		if response := sendDeliveryRequest(t, ctx, service, method, body); response.Err.GetCode() != pb.ErrorCode_ERROR_CODE_UNAVAILABLE {
			t.Fatalf("%s accepted a stale generation: %v", method, response.Err)
		}
	}
	instance, ok = registry.Get(id)
	if !ok {
		t.Fatal("stale report stopped the new instance")
	}
	_, safe := instance.Send(ctx, target, &pb.MessageChain{Segments: []*pb.Segment{{Data: &pb.Segment_Text{Text: &pb.TextSegment{Text: "batch-valid"}}}}})
	if safe != nil {
		t.Fatal(safe)
	}
	if generation.Load() == old {
		t.Fatal("instance reused the old generation")
	}

	// 4. 同一组件和代次的另一条连接无权向当前实例上报，即使请求带有正确的账号代次。
	other := mux.For(router.NewCaller(caller.PluginID, caller.GenerationID))
	current := generation.Load()
	for method, request := range map[string]proto.Message{
		wire.ServiceCoreAdapterDeliver: &pb.AdapterDeliverRequest{InstanceId: id, InstanceGeneration: current},
		wire.ServiceCoreAdapterCursor:  &pb.AdapterCursorRequest{InstanceId: id, InstanceGeneration: current, Cursor: []byte("other")},
		wire.ServiceCoreAdapterStatus:  &pb.AdapterStatusRequest{InstanceId: id, InstanceGeneration: current, State: pb.AdapterInstanceState_ADAPTER_INSTANCE_STATE_FAILED},
	} {
		failure := sendDeliveryRequest(t, ctx, other, method, request).Err
		if failure.GetCode() != pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT || !strings.Contains(failure.GetSafeMessage(), "identity mismatch") {
			t.Fatalf("%s did not reject another Session: %v", method, failure)
		}
	}

	// 5. 即使代次匹配，已超时的请求也不能推进游标。
	expired, cancel := context.WithDeadline(ctx, time.Now().Add(-time.Second))
	defer cancel()
	body := &pb.AdapterCursorRequest{InstanceId: id, InstanceGeneration: generation.Load(), Cursor: []byte("expired")}
	if response := sendDeliveryRequest(t, expired, service, wire.ServiceCoreAdapterCursor, body); response.Err.GetCode() != pb.ErrorCode_ERROR_CODE_DEADLINE_EXCEEDED {
		t.Fatalf("expired cursor update returned %v", response.Err)
	}
	if cursor, err := store.Chat.AdapterCursor(ctx, id); err != nil || string(cursor) != "committed" {
		t.Fatalf("expired update changed the cursor: %q, %v", cursor, err)
	}
}

// sendDeliveryRequest 送出带真实 Session 调用者身份的测试入站消息。
func sendDeliveryRequest(t *testing.T, ctx context.Context, service wire.Handler, target string, body proto.Message) wire.Response {
	t.Helper()
	data, err := proto.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return service(ctx, &wire.Inbound{Target: target, Payload: wire.Payload{
		Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF, SchemaID: validate.SchemaID(body), SchemaVersion: 1, Bytes: data,
	}})
}
