package integration

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/clock"
	"github.com/AlonaBot/AlonaBot/internal/componentresources"
	"github.com/AlonaBot/AlonaBot/internal/development"
	"github.com/AlonaBot/AlonaBot/sdk"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	sendapi "github.com/AlonaBot/AlonaBot/sdk/send"
	taskapi "github.com/AlonaBot/AlonaBot/sdk/task"
)

// reminder 是动态任务的持久化参数。
type reminder struct {
	Text string `json:"text"`
}

// remind 是调度用例共用的动态任务。
var remind = taskapi.Define[reminder]("remind")

// scheduler 登记静态和动态任务，并把测试步骤放进命令执行。
func scheduler(fired *journal, steps <-chan func(context.Context) error) development.Component {
	p := sdk.NewPlugin()
	p.Every("pulse", time.Minute).Handle(func(*sdk.TaskContext) error { fired.add("pulse"); return nil })
	taskapi.On(p, remind).Handle(func(c *sdk.TaskContext, args reminder) error {
		event := c.Event()
		payload := event.Payload.(*message.ScheduledPayload)
		if event.Actor != nil || event.Session != "" || payload.RunID == "" {
			return fmt.Errorf("scheduled call inherited an identity: %+v", event)
		}
		fired.add(payload.TaskKey + " " + args.Text)
		if payload.TaskKey == "hold" {
			<-c.Done()
			fired.add("hold cancelled")
			return nil
		}
		_, err := c.SendTo(loopSession, message.Text(args.Text), sendapi.Via(loopInstance))
		return err
	})
	p.Command("step").Handle(func(c *sdk.CommandContext) error { return (<-steps)(c) })
	return native("scheduler", p, componentresources.Resources{})
}

// TestScheduledTasks 验证动态任务的创建、替换、取消和暂停，以及 Core 重启后的恢复规则。
func TestScheduledTasks(t *testing.T) {
	var fired journal
	steps := make(chan func(context.Context) error, 1)
	start := time.Date(2030, time.January, 1, 8, 0, 30, 0, time.UTC)
	now := clock.New(start)
	components := []development.Component{scheduler(&fired, steps)}
	b := boot(t, setup{clock: now, components: components})
	in := func(step func(context.Context) error) {
		t.Helper()
		steps <- step
		b.expect("alice", "/step")
	}
	advance := func(d time.Duration, want ...string) {
		t.Helper()
		now.Advance(d)
		eventually(t, strings.Join(want, ", "), func() bool { return fired.count("") >= len(want) })
		got := fired.take()
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Fatalf("after %s fired %q, want %q", now.Now().Sub(start), got, want)
		}
	}

	// 1. 平台不能伪造调度事件；三种触发方式按同一时钟执行，同 key 的新实例整体替换旧实例。
	forged := incoming("alice", "")
	forged.Type, forged.Payload = "scheduled", &message.ScheduledPayload{JobID: "pulse", RunID: "forged"}
	if _, err := b.client.Inject(t.Context(), forged); err == nil || !strings.Contains(err.Error(), "unsupported adapter event type") {
		t.Fatalf("platform scheduled event error = %v", err)
	}
	in(func(ctx context.Context) error {
		if _, err := remind.At(ctx, start.Add(15*time.Second), reminder{"replaced"}, taskapi.Key("once")); err != nil {
			return err
		}
		if _, err := remind.At(ctx, start.Add(20*time.Second), reminder{"first"}, taskapi.Key("once")); err != nil {
			return err
		}
		if _, err := remind.Every(ctx, 50*time.Second, reminder{"again"}, taskapi.Key("every")); err != nil {
			return err
		}
		if _, err := remind.Cron(ctx, "1 8 * * *", reminder{"daily"}, taskapi.Key("cron")); err != nil {
			return err
		}
		tasks, err := remind.List(ctx)
		if once := slices.IndexFunc(tasks, func(task taskapi.Instance[reminder]) bool { return task.Key == "once" }); len(tasks) != 3 || once < 0 || tasks[once].Args.Text != "first" {
			t.Errorf("created tasks = %+v", tasks)
		}
		return err
	})
	advance(20*time.Second, "once first")
	advance(10*time.Second, "cron daily")
	advance(20*time.Second, "every again")
	advance(10*time.Second, "pulse")
	eventually(t, "task messages", func() bool { return len(b.platform.sends()) == 3 })

	// 2. 取消同时结束在途调用，暂停的静态任务不再安排下一次。
	in(func(ctx context.Context) error {
		if err := remind.Cancel(ctx, "cron"); err != nil {
			return err
		}
		_, err := remind.At(ctx, now.Now().Add(time.Second), reminder{"work"}, taskapi.Key("hold"))
		return err
	})
	advance(time.Second, "hold work")
	in(func(ctx context.Context) error {
		if err := remind.Cancel(ctx, "hold"); err != nil {
			return err
		}
		return taskapi.Pause(ctx, "pulse")
	})
	advance(0, "hold cancelled")
	advance(39*time.Second, "every again")
	now.Advance(25 * time.Second) // 越过 pulse 原定的下一次。
	in(func(ctx context.Context) error {
		state, err := taskapi.Status(ctx, "pulse")
		if err == nil && (!state.Paused || state.NextAt != nil || state.LastAt == nil || !state.LastAt.Equal(start.Add(time.Minute))) {
			t.Errorf("paused pulse = %+v", state)
		}
		return err
	})

	// 3. Core 停止期间到期的一次性任务不补跑，周期任务沿原起点继续，暂停状态保留。
	in(func(ctx context.Context) error {
		_, err := remind.At(ctx, now.Now().Add(10*time.Second), reminder{"missed"}, taskapi.Key("missed"))
		return err
	})
	b.stop()
	now.Advance(15 * time.Second)
	b = boot(t, setup{dir: b.dir, clock: now, components: components})
	in(func(ctx context.Context) error {
		tasks, err := remind.List(ctx)
		if err != nil {
			return err
		}
		if len(tasks) != 1 || tasks[0].Key != "every" || tasks[0].Args.Text != "again" || tasks[0].NextAt == nil || tasks[0].NextAt.Sub(start)%(50*time.Second) != 0 {
			t.Errorf("restored tasks = %+v", tasks)
		}
		return nil
	})
	jobs := read[struct {
		Jobs []struct {
			ID        string     `json:"job_id"`
			Paused    bool       `json:"paused"`
			NextRunAt *time.Time `json:"next_run_at"`
		} `json:"jobs"`
	}](b, "/api/v1/plugins/scheduler/jobs").Jobs
	if len(jobs) != 1 || jobs[0].ID != "pulse" || !jobs[0].Paused || jobs[0].NextRunAt != nil {
		t.Fatalf("restored jobs = %+v", jobs)
	}
	advance(10*time.Second, "every again")
	in(func(ctx context.Context) error {
		if err := remind.Cancel(ctx, "every"); err != nil {
			return err
		}
		return taskapi.Resume(ctx, "pulse")
	})
	advance(time.Minute, "pulse")
}
