// Package task 声明、登记与管理带 JSON 对象参数的动态任务，也控制静态任务状态。
package task

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	permissionapi "github.com/AlonaBot/AlonaBot/sdk/permission"
)

const (
	taskRoutePrefix = "task."
	taskKeyBytes    = 16 // 十六进制编码后为 32 字节，符合 Core 的 key 约束。
)

// Type 绑定任务名与参数类型；零值无效。
type Type[T any] struct{ name string }

// Define 声明带 JSON 对象参数的任务，类型规则由生成器与 Service 共用。
func Define[T any](name string) Type[T] { return Type[T]{name: name} }

// Builder 收集类型化任务；Handle 结束登记。
type Builder[T any] struct {
	scope   *registry.Scope[*sdk.RPCContext, *sdk.SubscriptionContext, *sdk.TaskContext, *sdk.ButtonContext, *sdk.ContinuationContext, permissionapi.Permission]
	handles int
	handler func(*sdk.TaskContext, T) error
}

var _ sdk.Builder[func(*sdk.TaskContext, struct{}) error] = (*Builder[struct{}])(nil)

// On 开始在插件或子插件上登记任务，任务名在整个插件内共享。
func On[T any](r sdk.Registrar, t Type[T]) *Builder[T] {
	scope := registry.For(r)
	scope.Check()
	b := &Builder[T]{scope: scope}
	scope.Tasks.Pending = append(scope.Tasks.Pending, func() (registry.Task[*sdk.TaskContext], error) {
		route := registry.Task[*sdk.TaskContext]{Name: t.name, SubID: scope.SubID}
		if b.handles != 1 || b.handler == nil {
			return route, fmt.Errorf("task %q requires exactly one non-nil Handle", t.name)
		}
		if _, _, err := registry.JSONType[T](); err != nil {
			return route, fmt.Errorf("task %q: %w", t.name, err)
		}
		typ := reflect.TypeFor[T]()
		if typ.Kind() != reflect.Struct && typ.Kind() != reflect.Map {
			return route, fmt.Errorf("task %q parameters must encode a JSON object", t.name)
		}
		handler := b.handler // 注册收集阶段固定本次 Session 的处理函数。
		route.Invoke = func(c *sdk.TaskContext) error {
			// 协议边界核对任务身份，解码成功后才进入用户函数。
			event, inbound := scope.TaskContext(c)
			payload := event.GetEventPayload().GetScheduled()
			if event.GetEventType() != "scheduled" || payload == nil || payload.GetTaskName() != t.name || payload.GetJobId() != taskRoutePrefix+t.name || inbound.Target != taskRoutePrefix+t.name {
				c.Logger().Warn("task invocation does not match registered task", "task_name", t.name)
				return errcode.InvalidArgument.Errorf("task %q invocation does not match registered task", t.name)
			}
			var args T
			if err := decodeTaskArgs(payload.GetTaskPayloadJson(), &args); err != nil {
				c.Logger().Warn("decode task payload failed", "task_name", t.name, "error", err)
				return errcode.InvalidArgument.Errorf("task %q payload: %v", t.name, err)
			}
			return handler(c, args)
		}
		return route, nil
	})
	return b
}

// Handle 结束任务登记；缺失、重复或 nil 函数在 Run 收集注册时报错。
func (b *Builder[T]) Handle(fn func(*sdk.TaskContext, T) error) {
	b.scope.Check()
	b.handles++
	b.handler = fn
}

// cronOption configures a key or time zone for a cron instance.
type cronOption interface{ apply(*taskOptions) }

// Option configures a task instance and can also be used with Cron.
type Option interface {
	cronOption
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

// Key selects an instance key. Core replaces the instance with the same task name and key.
//
//	key, err := reminder.At(ctx, when, args, task.Key("lunch"))
func Key(key string) Option { return instanceKey(key) }

// Timezone selects the IANA time zone for a cron trigger. An empty name uses UTC.
//
//	key, err := reminder.Cron(ctx, "0 9 * * *", args, task.Timezone("Asia/Shanghai"))
func Timezone(name string) cronOption { return cronZone(name) }

// At creates or replaces a one-time instance and returns its key on success.
//
//	key, err := reminder.At(ctx, when, args, task.Key("lunch"))
//
// Core validates the scheduled time and explicit keys.
func (t Type[T]) At(ctx context.Context, when time.Time, args T, opts ...Option) (string, error) {
	return t.set(ctx, &pb.TaskTrigger{Trigger: &pb.TaskTrigger_AtUnixMs{AtUnixMs: when.UnixMilli()}}, args, taskSettings(opts))
}

// Every creates or replaces an interval instance and returns its key on success.
//
//	key, err := reminder.Every(ctx, time.Hour, args, task.Key("hourly"))
//
// Core validates the interval and explicit keys.
func (t Type[T]) Every(ctx context.Context, d time.Duration, args T, opts ...Option) (string, error) {
	return t.set(ctx, &pb.TaskTrigger{Trigger: &pb.TaskTrigger_IntervalMs{IntervalMs: uint64(d / time.Millisecond)}}, args, taskSettings(opts))
}

// Cron creates or replaces a cron instance and returns its key on success.
//
//	key, err := reminder.Cron(ctx, "0 9 * * *", args, task.Key("morning"), task.Timezone("Asia/Shanghai"))
//
// Core validates the five-field expression, IANA time zone, and explicit keys. The default time zone is UTC.
func (t Type[T]) Cron(ctx context.Context, expr string, args T, opts ...cronOption) (string, error) {
	return t.set(ctx, &pb.TaskTrigger{Trigger: &pb.TaskTrigger_Cron{Cron: expr}}, args, taskSettings(opts))
}

// taskSettings applies options in call order so the last option for a field wins.
func taskSettings[O cronOption](opts []O) taskOptions {
	var options taskOptions
	for _, option := range opts {
		option.apply(&options)
	}
	return options
}

// set submits a JSON object and trigger to Core, returning the explicit or generated key on success.
func (t Type[T]) set(ctx context.Context, trigger *pb.TaskTrigger, args T, options taskOptions) (string, error) {
	// 1. Require an active session, then prepare the payload and instance key.
	if _, err := registry.Session(ctx); err != nil {
		return "", err
	}
	trigger.Timezone = options.timezone
	encoded, err := json.Marshal(args)
	if err != nil {
		return "", errcode.InvalidArgument.Errorf("encode task %q parameters: %v", t.name, err)
	}
	if !validate.IsJSONObject(encoded) {
		return "", errcode.InvalidArgument.Errorf("task %q parameters must encode a JSON object", t.name)
	}
	if !options.keySet {
		var random [taskKeyBytes]byte
		if _, err := io.ReadFull(rand.Reader, random[:]); err != nil {
			return "", fmt.Errorf("generate task %q key: %w", t.name, err)
		}
		options.key = hex.EncodeToString(random[:])
	}

	// 2. Submit through the fixed service to retain parent identity and Core errors.
	_, err = registry.Proto[*pb.TaskSetRequest, *pb.TaskSetResponse](wire.ServiceTaskSet).Call(ctx, &pb.TaskSetRequest{
		TaskName: t.name, Key: options.key, Trigger: trigger, PayloadJson: string(encoded),
	})
	if err != nil {
		return "", err
	}
	return options.key, nil
}

// Cancel 删除实例并协作取消其在途调用，保留 Core 的错误码。
func (t Type[T]) Cancel(ctx context.Context, key string) error {
	_, err := registry.Proto[*pb.TaskCancelRequest, *pb.TaskCancelResponse](wire.ServiceTaskCancel).Call(ctx, &pb.TaskCancelRequest{TaskName: t.name, Key: key})
	return err
}

// Instance 保留实例的完整参数与互斥触发规则；未选的触发字段为零值。
type Instance[T any] struct {
	Key            string
	Args           T
	At             time.Time
	Interval       time.Duration
	Cron, Timezone string
	NextAt         *time.Time // nil 表示协议中没有安排下一次触发。
}

// List 按 Core 的 key 顺序读取全部分页；任一页失败返回错误。
func (t Type[T]) List(ctx context.Context) ([]Instance[T], error) {
	request := &pb.TaskListRequest{TaskName: t.name}
	var instances []Instance[T]
	for {
		response, err := registry.Proto[*pb.TaskListRequest, *pb.TaskListResponse](wire.ServiceTaskList).Call(ctx, request)
		if err != nil {
			return nil, err
		}
		for _, value := range response.Instances {
			instance := Instance[T]{Key: value.Key, NextAt: optionalTaskTime(value.NextAtUnixMs)}
			if err := decodeTaskArgs(value.PayloadJson, &instance.Args); err != nil {
				return nil, errcode.InvalidArgument.Errorf("decode task %q instance %q: %v", t.name, value.Key, err)
			}
			switch trigger := value.GetTrigger().GetTrigger().(type) {
			case *pb.TaskTrigger_AtUnixMs:
				instance.At = time.UnixMilli(trigger.AtUnixMs)
			case *pb.TaskTrigger_IntervalMs:
				instance.Interval = time.Duration(trigger.IntervalMs) * time.Millisecond
			case *pb.TaskTrigger_Cron:
				instance.Cron, instance.Timezone = trigger.Cron, value.Trigger.Timezone
			default:
				return nil, errcode.Internal.Errorf("task %q instance %q has no trigger", t.name, value.Key)
			}
			instances = append(instances, instance)
		}
		if response.NextAfterKey == nil {
			return instances, nil
		}
		request.AfterKey = response.NextAfterKey
	}
}

// decodeTaskArgs 在目标参数对象中解码 JSON，拒绝非对象载荷。
func decodeTaskArgs[T any](payload string, args *T) error {
	if !validate.IsJSONObject([]byte(payload)) {
		return errors.New("parameters must be a JSON object")
	}
	return json.Unmarshal([]byte(payload), args)
}

// optionalTaskTime 转换可选 Unix 毫秒时间，未提供时返回 nil。
func optionalTaskTime(ms *int64) *time.Time {
	if ms == nil {
		return nil
	}
	value := time.UnixMilli(*ms)
	return &value
}

var _ sdk.Builder[func(*sdk.TaskContext, int) error] = (*Builder[int])(nil)
