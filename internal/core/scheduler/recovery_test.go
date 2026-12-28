package scheduler

import (
	"context"
	"testing"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/state/schedule"
	"github.com/AlonaBot/AlonaBot/internal/shared/clock"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"google.golang.org/protobuf/proto"
)

type reminderPlugin struct {
	router.Plugin
	calls chan *pb.ScheduledPayload
}

// PluginID 返回持久化任务所属的组件。
func (p reminderPlugin) PluginID() string { return "reminder" }

// Activated 模拟已激活的 Session。
func (p reminderPlugin) Activated() bool { return true }

// Routes 只登记恢复后仍可执行的提醒。
func (p reminderPlugin) Routes() []*pb.RouteDescriptor {
	return []*pb.RouteDescriptor{{Kind: pb.RouteKind_ROUTE_KIND_TASK, Spec: &pb.RouteDescriptor_Task{Task: &pb.TaskSpec{Name: "remind"}}}}
}

// Call 记录实际发给 Handler 的载荷，覆盖原定时间的协议转换。
func (p reminderPlugin) Call(_ context.Context, request wire.Request) (wire.Response, error) {
	var handler pb.HandlerRequest
	if err := proto.Unmarshal(request.Payload.Bytes, &handler); err != nil {
		return wire.Response{}, err
	}
	p.calls <- handler.GetEvent().GetEventPayload().GetScheduled()
	return wire.Response{}, nil
}

// TestOverdueTasksSurviveRecovery 验证休眠唤醒交接保留队列，重载只恢复尚未派发的定义。
func TestOverdueTasksSurviveRecovery(t *testing.T) {
	ctx := t.Context()
	store, err := state.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	}()
	p := reminderPlugin{calls: make(chan *pb.ScheduledPayload, 3)}
	id := p.PluginID()
	if err := store.Component.AddInstall(ctx, component.Install{PluginID: id, Role: component.RolePlugin, BuildDigest: []byte("test")}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	earlier := now.AddDate(-1, 0, 0)
	for _, task := range []schedule.Task{
		{PluginID: id, Name: "remind", Key: "a", At: now},
		{PluginID: id, Name: "remind", Key: "b", At: earlier},
		{PluginID: id, Name: "removed", Key: "c", At: earlier},
	} {
		if err := store.Schedule.SetTask(ctx, task, 3); err != nil {
			t.Fatal(err)
		}
	}

	// 1. 业务入口尚未就绪时排空，两个到期的提醒都应保留。
	awake := make(chan struct{})
	s := New(Options{Store: store, Clock: clock.New(now), JobTimeout: time.Minute, TaskConcurrency: 1, EnsureActive: func(ctx context.Context, _ string, _ int64) (func(), error) {
		select {
		case <-awake:
			return func() {}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}})
	defer s.Close()
	if err := s.Attach(ctx, p, now); err != nil {
		t.Fatal(err)
	}
	if got := s.TasksStats(id); got != (TaskStats{Expired: 1, Queued: 2}) {
		t.Fatal(got)
	}
	s.Drain(id)

	// 2. 第一个任务占用唯一名额等待唤醒，第二个任务仍在队列中。
	if err := s.AttachSuspended(ctx, id, "", p.Routes()); err != nil {
		t.Fatal(err)
	}
	s.Ready(id)
	if got := s.TasksStats(id); got != (TaskStats{Expired: 1, Running: 1, Queued: 1}) {
		t.Fatal(got)
	}
	if err := s.Attach(ctx, p, now); err != nil {
		t.Fatal(err)
	}
	s.Ready(id)
	close(awake)
	for _, want := range []time.Time{earlier, now} {
		select {
		case got := <-p.calls:
			if got.GetScheduledAtUnixMs() != want.UnixMilli() {
				t.Fatalf("got %v, want %v", got, want)
			}
		case <-time.After(time.Second):
			t.Fatalf("missing reminder for %v", want)
		}
	}

	// 3. 重载后已消费的任务既不再排队，也不计入过期清理。
	s.Drain(id)
	if err := s.Attach(ctx, p, now); err != nil {
		t.Fatal(err)
	}
	s.Ready(id)
	if got := s.TasksStats(id); got.Queued != 0 || got.Expired != 1 {
		t.Fatal(got)
	}
	if tasks, err := store.Schedule.Tasks(ctx, id, ""); err != nil || len(tasks) != 0 {
		t.Fatalf("tasks = %v, err = %v", tasks, err)
	}
}
