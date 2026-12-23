package router

import (
	"context"
	"slices"
	"testing"
	"testing/synctest"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
)

// TestDispatchInAdmissionOrder 验证同一会话中同一用户的后续消息等前一条完成预处理后才开始分发。
func TestDispatchInAdmissionOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		var completed []string
		r := New(Options{Concurrency: 2, QueueEvents: 2, QueueBytes: 1024, PreEvent: func(_ context.Context, ev *pb.Event) (*pb.EventPayload, bool, error) {
			if ev.EventId == "first" {
				<-release
			}
			completed = append(completed, ev.EventId)
			return nil, true, nil
		}})
		r.Start()
		ev := &pb.Event{EventType: "message.created", Target: &pb.Target{AdapterInstanceId: "one", ChatId: "chat"}, Actor: &pb.Actor{ExternalUserId: "user"}}
		for _, id := range []string{"first", "second"} {
			ev.EventId = id
			if err := r.Deliver(t.Context(), ev); err != nil {
				t.Fatal(err)
			}
		}
		synctest.Wait()
		if stats := r.Stats(); stats.Running != 1 || stats.Queued != 1 {
			t.Errorf("while first message is blocked: %+v", stats)
		}
		close(release)
		synctest.Wait()
		if err := r.Close(t.Context()); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(completed, []string{"first", "second"}) {
			t.Fatalf("dispatch order: %v", completed)
		}
	})
}
