// Package task schedules typed instances and controls static jobs.
//
// Use [New] to declare a dynamic task, and register its handler with
// sdk.Plugin.OnTask. [Type.At], [Type.Every] and [Type.Cron] schedule instances.
// Use [Type.List] and [Type.Cancel] to inspect or remove them. [Pause], [Resume]
// and [Status] operate on static jobs registered with the plugin.
//
// # Scheduling instances
//
// [Type.At], [Type.Every] and [Type.Cron] require a registered task name and
// args that encode to a JSON object within Core's TASK_PAYLOAD_BYTES limit.
// See [Key] for the instance key rules. An invalid trigger, key or payload
// returns [errcode.InvalidArgument]. An unregistered task name returns
// [errcode.NotFound] when the rest of the request is valid.
//
// See [Scheduled tasks].
//
// [Scheduled tasks]: https://alonabot.github.io/en/docs/advanced/schedule
package task

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	internaldecl "github.com/AlonaBot/AlonaBot/sdk/internal/declaration"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
)

const taskKeyBytes = 16 // Encodes as 32 hexadecimal characters to satisfy the Core key contract.

// Type binds a task name to its parameter type. The zero value is invalid.
type Type[T any] internaldecl.Task[T]

// New declares a named task with JSON object parameters.
//
// Declare the argument type and register the handler during plugin construction.
//
//	reminder := task.New[ReminderArgs]("reminder")
//	p.OnTask(reminder).Handle(func(c *sdk.TaskContext, args ReminderArgs) error {
//		_, err := c.SendTo(args.Chat, message.Text(args.Text))
//		return err
//	})
//
// T must be a named package-level type that encodes a JSON object. name must
// be unique within the plugin, at most 64 bytes, and start with a lowercase
// ASCII letter. The remaining characters may be lowercase ASCII letters,
// digits, underscores, dots or hyphens. Register the handler during plugin
// construction before scheduling an instance.
func New[T any](name string) Type[T] { return Type[T](internaldecl.NewTask[T](name)) }

// CronOption configures a key or time zone for a cron instance.
type CronOption interface{ apply(*taskOptions) }

// Option configures a task instance and can also be used with Cron.
type Option interface {
	CronOption
	keyOption()
}

type taskOptions struct {
	key, timezone string
	keySet        bool
}

// instanceKey stores an explicit key, including an empty key for Core to validate.
type instanceKey string

// apply selects the key to use for this instance.
func (k instanceKey) apply(o *taskOptions) { o.key, o.keySet = string(k), true }

// keyOption marks an option that applies to every trigger.
func (instanceKey) keyOption() {}

// cronZone stores the time zone for a cron trigger.
type cronZone string

// apply selects the trigger's time zone.
func (z cronZone) apply(o *taskOptions) { o.timezone = string(z) }

// Key selects the instance key. Core replaces the instance with the same task name and key.
//
//	key, err := reminder.At(ctx, when, args, task.Key("lunch"))
//
// The key must be 1 to 128 bytes of valid UTF-8. Omitting Key generates
// a fresh key for each scheduling call.
func Key(key string) Option { return instanceKey(key) }

// Timezone selects the IANA time zone for a cron trigger. An empty name uses UTC.
//
//	key, err := reminder.Cron(ctx, "0 9 * * *", args, task.Timezone("Asia/Shanghai"))
//
// Core rejects Local and unknown time zones with [errcode.InvalidArgument].
func Timezone(name string) CronOption { return cronZone(name) }

// At creates or replaces a one-time instance and returns its key on success.
//
// If the task falls due while offline and its handler is still registered,
// Core queues it once on recovery, regardless of how late it is.
//
// Create a new one-time reminder and keep its generated key.
//
//	key, err := reminder.At(ctx, time.Now().Add(10*time.Minute), args)
//	if err != nil {
//		return err
//	}
//	return c.Reply("Reminder scheduled: " + key)
//
// Replace a one-time reminder using its stable key.
//
//	_, err := reminder.At(ctx, newTime, args, task.Key("lunch"))
//	return err
//
// when must be later than Core's current time at millisecond precision.
// Core returns [errcode.InvalidArgument] for an invalid time.
func (t Type[T]) At(ctx context.Context, when time.Time, args T, opts ...Option) (string, error) {
	return t.set(ctx, &pb.TaskTrigger{Trigger: &pb.TaskTrigger_AtUnixMs{AtUnixMs: when.UnixMilli()}}, args, taskSettings(opts))
}

// Every creates or replaces an interval instance and returns its key on success.
//
// Start a new repeating reminder and return its generated key.
//
//	key, err := reminder.Every(ctx, time.Hour, args)
//	if err != nil {
//		return err
//	}
//	return c.Reply("Repeating reminder: " + key)
//
// Change the interval of an existing reminder with a stable key.
//
//	_, err := reminder.Every(ctx, 30*time.Minute, args, task.Key("ticket-check"))
//	return err
//
// d must be at least one second and is sent in whole milliseconds. An
// invalid interval returns [errcode.InvalidArgument].
func (t Type[T]) Every(ctx context.Context, d time.Duration, args T, opts ...Option) (string, error) {
	return t.set(ctx, &pb.TaskTrigger{Trigger: &pb.TaskTrigger_IntervalMs{IntervalMs: uint64(d / time.Millisecond)}}, args, taskSettings(opts))
}

// Cron creates or replaces a cron instance and returns its key on success.
//
// Start a weekday reminder on the default UTC schedule.
//
//	key, err := reminder.Cron(ctx, "0 9 * * 1-5", args)
//	if err != nil {
//		return err
//	}
//	return c.Reply("Weekday reminder: " + key)
//
// Keep one local-time reminder per chat by reusing the chat SID as its key.
//
//	_, err := reminder.Cron(ctx, "0 9 * * 1-5", args, task.Key(c.Session()), task.Timezone("Asia/Shanghai"))
//	return err
//
// expr has five fields in order: minute, hour, day of month, month and day
// of week. Use numeric values, *, ranges a-b, comma lists, and positive
// steps on * or a-b. Both 0 and 7 mean Sunday. If both day fields are
// restricted, either can match. Core rejects names, macros, seconds,
// special characters such as L, W or #, and expressions with no occurrence.
// The default time zone is UTC. Use [Timezone] to select an IANA zone.
// An invalid expression or zone returns [errcode.InvalidArgument].
func (t Type[T]) Cron(ctx context.Context, expr string, args T, opts ...CronOption) (string, error) {
	return t.set(ctx, &pb.TaskTrigger{Trigger: &pb.TaskTrigger_Cron{Cron: expr}}, args, taskSettings(opts))
}

// taskSettings applies options in call order so the last option for a field wins.
func taskSettings[O CronOption](opts []O) taskOptions {
	var options taskOptions
	for _, option := range opts {
		option.apply(&options)
	}
	return options
}

// set submits a JSON object and trigger to Core, returning the explicit or generated key on success.
func (t Type[T]) set(ctx context.Context, trigger *pb.TaskTrigger, args T, options taskOptions) (string, error) {
	// 1. Require an active session, then prepare the payload and instance key.
	if _, err := registry.WireSession(ctx); err != nil {
		return "", err
	}
	name := internaldecl.Task[T](t).Name()
	trigger.Timezone = options.timezone
	encoded, err := json.Marshal(args)
	if err != nil {
		return "", errcode.InvalidArgument.Errorf("encode task %q parameters: %v", name, err)
	}
	if !validate.IsJSONObject(encoded) {
		return "", errcode.InvalidArgument.Errorf("task %q parameters must encode a JSON object", name)
	}
	if !options.keySet {
		var random [taskKeyBytes]byte
		if _, err := io.ReadFull(rand.Reader, random[:]); err != nil {
			return "", fmt.Errorf("generate task %q key: %w", name, err)
		}
		options.key = hex.EncodeToString(random[:])
	}

	// 2. Submit through the fixed service to retain parent identity and Core errors.
	_, err = registry.Proto[*pb.TaskSetRequest, *pb.TaskSetResponse](wire.ServiceTaskSet).Call(ctx, &pb.TaskSetRequest{
		TaskName: name, Key: options.key, Trigger: trigger, PayloadJson: string(encoded),
	})
	if err != nil {
		return "", err
	}
	return options.key, nil
}

// Cancel removes the instance and requests cancellation of its in-flight handler.
//
// Cancel a scheduled reminder by the key you stored.
//
//	return reminder.Cancel(ctx, key)
//
// Treat an already-absent reminder as a successful removal.
//
//	err := reminder.Cancel(ctx, key)
//	if errcode.Of(err) == errcode.NotFound {
//		return nil
//	}
//	return err
//
// Use the key returned when the instance was scheduled. An empty task name
// or a key that violates [Key]'s rules returns [errcode.InvalidArgument].
// A valid key naming neither a stored instance nor an in-flight call returns
// [errcode.NotFound].
func (t Type[T]) Cancel(ctx context.Context, key string) error {
	_, err := registry.Proto[*pb.TaskCancelRequest, *pb.TaskCancelResponse](wire.ServiceTaskCancel).Call(ctx, &pb.TaskCancelRequest{TaskName: internaldecl.Task[T](t).Name(), Key: key})
	return err
}

// Instance holds the parameters and one trigger. Unused trigger fields are zero.
type Instance[T any] struct {
	Key            string
	Args           T
	At             time.Time
	Interval       time.Duration
	Cron, Timezone string
	NextAt         *time.Time // Nil when no next dispatch time was reported.
}

// List returns all instances of this task in key order.
//
// Inspect the next run times for all instances of this task.
//
//	instances, err := reminder.List(ctx)
//	if err != nil {
//		return err
//	}
//	for _, instance := range instances {
//		slog.Info("reminder schedule", "key", instance.Key, "next", instance.NextAt)
//	}
//
// Each instance carries its original args and trigger. A page or decode
// error returns a nil list, even if earlier pages were read.
func (t Type[T]) List(ctx context.Context) ([]Instance[T], error) {
	name := internaldecl.Task[T](t).Name()
	request := &pb.TaskListRequest{TaskName: name}
	var instances []Instance[T]

	for {
		// Read one page, then decode every instance before advancing its cursor.
		response, err := registry.Proto[*pb.TaskListRequest, *pb.TaskListResponse](wire.ServiceTaskList).Call(ctx, request)
		if err != nil {
			return nil, err
		}

		for _, value := range response.Instances {
			instance := Instance[T]{Key: value.Key, NextAt: optionalTaskTime(value.NextAtUnixMs)}
			if err := registry.DecodeTaskArgs(value.PayloadJson, &instance.Args); err != nil {
				return nil, errcode.InvalidArgument.Errorf("decode task %q instance %q: %v", name, value.Key, err)
			}

			switch trigger := value.GetTrigger().GetTrigger().(type) {
			case *pb.TaskTrigger_AtUnixMs:
				instance.At = time.UnixMilli(trigger.AtUnixMs)
			case *pb.TaskTrigger_IntervalMs:
				instance.Interval = time.Duration(trigger.IntervalMs) * time.Millisecond
			case *pb.TaskTrigger_Cron:
				instance.Cron, instance.Timezone = trigger.Cron, value.Trigger.Timezone
			default:
				return nil, errcode.Internal.Errorf("task %q instance %q has no trigger", name, value.Key)
			}
			instances = append(instances, instance)
		}

		if response.NextAfterKey == nil {
			return instances, nil
		}
		request.AfterKey = response.NextAfterKey
	}
}

// optionalTaskTime converts optional Unix milliseconds to a time. An absent field returns nil.
func optionalTaskTime(ms *int64) *time.Time {
	if ms == nil {
		return nil
	}
	value := time.UnixMilli(*ms)
	return &value
}
