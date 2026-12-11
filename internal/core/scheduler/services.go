package scheduler

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/schedule"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	schedulestate "github.com/AlonaBot/AlonaBot/internal/core/state/schedule"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

const maxTaskKeyBytes = 128

// Services 将六个固定服务绑定到 Mux；current 核对调用者的当前 Session。
func (s *Scheduler) Services(m *router.Mux, current func(router.Caller) (router.Plugin, bool)) {
	for _, name := range []string{wire.ServiceTaskSet, wire.ServiceTaskCancel, wire.ServiceTaskList, wire.ServiceJobPause, wire.ServiceJobResume, wire.ServiceJobStatus} {
		m.Handle(name, func(ctx context.Context, c router.Caller, in *wire.Inbound) wire.Response {
			s.mu.Lock()
			defer s.mu.Unlock()
			p, ok := current(c)
			plugin := s.plugins[c.PluginID]
			if !ok || !p.Activated() || s.closed || plugin == nil || plugin.current == nil || plugin.current.suspended || !plugin.current.plugin.Activated() || !sameRoutes(p, plugin.current.plugin) {
				return failure(pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, "task services require the current activated Session")
			}
			switch in.Target {
			case wire.ServiceTaskSet:
				return s.set(ctx, c.PluginID, plugin, in)
			case wire.ServiceTaskCancel:
				return s.cancel(ctx, c.PluginID, plugin, in)
			case wire.ServiceTaskList:
				return s.list(ctx, c.PluginID, plugin, in)
			default:
				return s.job(ctx, c.PluginID, plugin, in)
			}
		})
	}
}

// sameRoutes 比较同一次注册的描述对象身份，避免 Router 已切换时继续使用旧注册。
func sameRoutes(a, b router.Plugin) bool {
	return slices.Equal(a.Routes(), b.Routes())
}

// decode 按定时服务契约校验并解码 Protobuf 载荷。
func decode(in *wire.Inbound, request proto.Message) error {
	if in.Payload.Encoding != pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF || in.Payload.SchemaID != validate.SchemaID(request) || in.Payload.SchemaVersion != handlerSchemaVersion {
		return fmt.Errorf("expected %s protobuf schema version %d", validate.SchemaID(request), handlerSchemaVersion)
	}
	if err := proto.Unmarshal(in.Payload.Bytes, request); err != nil {
		return fmt.Errorf("invalid task protobuf: %w", err)
	}
	return nil
}

// failure 构造带指定错误码的定时服务失败响应。
func failure(code pb.ErrorCode, message string) wire.Response {
	return wire.Response{Err: &pb.ErrorInfo{Code: code, SafeMessage: message}}
}

// response 编码定时服务的 Protobuf 响应，编码失败时返回内部错误。
func response(result proto.Message) wire.Response {
	encoded, err := proto.Marshal(result)
	if err != nil {
		return failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "encode task response: "+err.Error())
	}
	return wire.Response{Payload: wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF, SchemaID: validate.SchemaID(result), SchemaVersion: handlerSchemaVersion, Bytes: encoded}}
}

// storageFailure 保留可公开的验证错误，其他存储错误记录在 Core 日志。
func storageFailure(pluginID string, err error) wire.Response {
	var validation *validate.Error
	if errors.As(err, &validation) {
		return failure(validation.Code, validation.Message)
	}
	// 完整错误留在 Core 诊断中；安全错误通道不泄露宿主路径或任务参数。
	slog.Error(fmt.Sprintf("Task storage operation failed for component %s: %v", pluginID, err), "plugin_id", pluginID, "error", err)
	return failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "task storage operation failed")
}

// validKey 检查定时任务键是否为非空且在约定字节数内的 UTF-8。
func validKey(key string) bool {
	return len(key) > 0 && len(key) <= maxTaskKeyBytes && utf8.ValidString(key)
}

// scheduledFrameSize 为定时调用估算固定大小及最大可变字段开销。
func scheduledFrameSize(task *schedulestate.Task) int {
	// 周期任务与重开 Session 会改变时间和编号；按最大 varint 宽度预留这几个字段。
	stamp := time.UnixMilli(-1)
	id := strings.Repeat("0", invocationIDBytes*2)
	routeID := "task." + task.Name
	request := scheduledRequest(&registeredJob{routeID: routeID, jobID: routeID}, stamp, stamp, id, id, task)
	base := proto.Size(&pb.Envelope{ProtocolMajor: validate.ProtocolMajor, ProtocolMinor: validate.ProtocolMinor,
		SessionId: make([]byte, validate.SessionIDLen), Kind: pb.FrameKind_FRAME_KIND_REQUEST, InitiatorSide: pb.InitiatorSide_INITIATOR_SIDE_CORE,
		CallId: math.MaxUint64, DeadlineUnixMs: proto.Int64(-1), Target: routeID, TraceId: make([]byte, invocationIDBytes),
		PayloadEncoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF, SchemaId: validate.SchemaID(request), SchemaVersion: handlerSchemaVersion})
	return base + protowire.SizeTag(15) + protowire.SizeBytes(proto.Size(request))
}

// set 保存并注册定时任务定义。持久化失败时保留旧定时器及队列。
func (s *Scheduler) set(ctx context.Context, pluginID string, plugin *pluginJobs, in *wire.Inbound) wire.Response {
	// 1. 所有输入校验完毕后才写入；失败保留旧定义、timer 和队列。
	request := &pb.TaskSetRequest{}
	if err := decode(in, request); err != nil {
		return failure(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	if !validKey(request.Key) {
		return failure(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "task key must be 1 to 128 bytes of valid UTF-8")
	}
	if int64(len(request.PayloadJson)) > s.payloadBytes || !utf8.ValidString(request.PayloadJson) || !validate.IsJSONObject([]byte(request.PayloadJson)) {
		return failure(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "task payload must be a JSON object within TASK_PAYLOAD_BYTES")
	}
	now := s.now()
	task := schedulestate.Task{PluginID: pluginID, Name: request.TaskName, Key: request.Key, PayloadJSON: request.PayloadJson, CreatedAt: now}
	if request.Trigger == nil {
		return failure(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "task trigger is required")
	}
	var trigger schedule.Trigger
	var err error
	switch t := request.Trigger.GetTrigger().(type) {
	case *pb.TaskTrigger_AtUnixMs:
		task.At = time.UnixMilli(t.AtUnixMs)
		if !task.At.After(now) {
			return failure(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "task at must be in the future")
		}
	case *pb.TaskTrigger_IntervalMs:
		if t.IntervalMs > uint64(math.MaxInt64/int64(time.Millisecond)) {
			return failure(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "task interval exceeds duration range")
		}
		task.Interval = time.Duration(t.IntervalMs) * time.Millisecond
		task.Anchor = now
		trigger, err = schedule.Interval(task.Interval)
	case *pb.TaskTrigger_Cron:
		task.Cron, task.Timezone = t.Cron, request.Trigger.Timezone
		if task.Timezone == "" {
			task.Timezone = "UTC"
		}
		trigger, err = schedule.Cron(task.Cron, task.Timezone)
	default:
		return failure(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "task requires exactly one trigger")
	}
	if err != nil {
		return failure(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	if task.Cron == "" && request.Trigger.Timezone != "" {
		return failure(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "timezone only applies to cron")
	}
	if !plugin.current.names[request.TaskName] {
		return failure(pb.ErrorCode_ERROR_CODE_NOT_FOUND, "task name is not registered")
	}
	if scheduledFrameSize(&task) > wire.MaxFrame {
		return failure(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "task scheduled request exceeds frame limit")
	}
	if err := s.store.Schedule.SetTask(ctx, task, s.maxTasks); err != nil {
		return storageFailure(pluginID, err)
	}

	// 2. 提交成功才替换本 Session 的未来安排；同键旧在途调用继续持有稳定槽。
	key := taskKey{task.Name, task.Key}
	removeTask(plugin.current, key)
	registered := &registeredTask{definition: task, trigger: trigger, state: s.taskState(plugin, key)}
	plugin.current.tasks[key] = registered
	s.armTask(pluginID, plugin.current, registered, now)
	return response(&pb.TaskSetResponse{NextAtUnixMs: registered.next.UnixMilli()})
}

// cancel 删除定时任务定义和待运行登记，并向同键在途调用发出取消信号。
func (s *Scheduler) cancel(ctx context.Context, pluginID string, plugin *pluginJobs, in *wire.Inbound) wire.Response {
	request := &pb.TaskCancelRequest{}
	if err := decode(in, request); err != nil {
		return failure(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	if request.TaskName == "" || !validKey(request.Key) {
		return failure(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "task name and valid key are required")
	}
	key := taskKey{request.TaskName, request.Key}
	js := plugin.tasks[key]
	err := s.store.Schedule.DeleteTask(ctx, pluginID, key.name, key.key)
	if err != nil {
		if !errors.Is(err, database.ErrNotFound) {
			return storageFailure(pluginID, err)
		}
		if js == nil || js.running == nil {
			return failure(pb.ErrorCode_ERROR_CODE_NOT_FOUND, "task instance not found")
		}
	} else if !plugin.current.names[key.name] {
		plugin.taskStats.Unregistered--
	}
	removeTask(plugin.current, key)
	if js != nil && js.running != nil {
		js.running.cancel()
	} else {
		delete(plugin.tasks, key)
	}
	return response(&pb.TaskCancelResponse{})
}

// taskTrigger 将持久化的触发方式转为协议中的时间、间隔或 Cron 表达式。
func taskTrigger(task schedulestate.Task) *pb.TaskTrigger {
	switch {
	case !task.At.IsZero():
		return &pb.TaskTrigger{Trigger: &pb.TaskTrigger_AtUnixMs{AtUnixMs: task.At.UnixMilli()}}
	case task.Interval != 0:
		return &pb.TaskTrigger{Trigger: &pb.TaskTrigger_IntervalMs{IntervalMs: uint64(task.Interval / time.Millisecond)}}
	default:
		return &pb.TaskTrigger{Trigger: &pb.TaskTrigger_Cron{Cron: task.Cron}, Timezone: task.Timezone}
	}
}

// list 按完整 protobuf 和 RESPONSE Envelope 的真实编码大小分页，游标只在还有数据时出现。
func (s *Scheduler) list(ctx context.Context, pluginID string, plugin *pluginJobs, in *wire.Inbound) wire.Response {
	// 1. 解码任务名和可选游标，读取并按键排序，排除已经翻过的记录。
	request := &pb.TaskListRequest{}
	if err := decode(in, request); err != nil {
		return failure(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, err.Error())
	}
	if request.TaskName == "" || (request.AfterKey != nil && !validKey(*request.AfterKey)) {
		return failure(pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "task name and valid cursor are required")
	}

	tasks, err := s.store.Schedule.Tasks(ctx, pluginID, request.TaskName)
	if err != nil {
		return storageFailure(pluginID, err)
	}
	slices.SortFunc(tasks, func(a, b schedulestate.Task) int { return strings.Compare(a.Key, b.Key) })
	tasks = slices.DeleteFunc(tasks, func(t schedulestate.Task) bool { return request.AfterKey != nil && t.Key <= *request.AfterKey })

	// 2. 按帧大小分页。试加非末条实例时为游标计入空间，实际截页才返回游标。
	result := &pb.TaskListResponse{}
	base := proto.Size(&pb.Envelope{ProtocolMajor: validate.ProtocolMajor, ProtocolMinor: validate.ProtocolMinor, SessionId: make([]byte, validate.SessionIDLen), Kind: pb.FrameKind_FRAME_KIND_RESPONSE, InitiatorSide: pb.InitiatorSide_INITIATOR_SIDE_PLUGIN, CallId: in.CallID, PayloadEncoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF, SchemaId: validate.SchemaID(result), SchemaVersion: handlerSchemaVersion})
	size := 0
	for i, task := range tasks {
		instance := &pb.TaskInstance{Key: task.Key, Trigger: taskTrigger(task), PayloadJson: task.PayloadJSON}
		if registered := plugin.current.tasks[taskKey{task.Name, task.Key}]; registered != nil && !registered.next.IsZero() {
			instance.NextAtUnixMs = proto.Int64(registered.next.UnixMilli())
		}

		itemSize := protowire.SizeTag(1) + protowire.SizeBytes(proto.Size(instance))
		candidate := size + itemSize
		if i+1 < len(tasks) {
			candidate += protowire.SizeTag(2) + protowire.SizeBytes(len(task.Key))
		}
		if base+protowire.SizeTag(15)+protowire.SizeBytes(candidate) > wire.MaxFrame {
			if len(result.Instances) == 0 {
				return failure(pb.ErrorCode_ERROR_CODE_RESOURCE_EXHAUSTED, "one task instance exceeds frame limit")
			}
			result.NextAfterKey = proto.String(result.Instances[len(result.Instances)-1].Key)
			return response(result)
		}
		result.Instances = append(result.Instances, instance)
		size += itemSize
	}
	return response(result)
}
