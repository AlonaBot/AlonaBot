package sdk

import (
	"errors"
	"fmt"
	"reflect"
	"strings"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	internaldecl "github.com/AlonaBot/AlonaBot/sdk/internal/declaration"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/AlonaBot/AlonaBot/sdk/task"
)

const taskRoutePrefix = "task."

// collectTasks 重建已收集的动态任务并更新对应路由的子插件归属，汇总登记和协议校验错误。
func collectTasks(root *Plugin, reg *registration) error {
	reg.tasks = nil
	var errs []error
	for _, finish := range root.tasks.Pending {
		task, err := finish()
		if err != nil {
			errs = append(errs, err)
			continue
		}
		reg.tasks = append(reg.tasks, task)
		reg.subPlugins[taskRoutePrefix+task.Name] = task.SubID
	}
	// 仅校验 task 前缀相关路由；HTTP Listener 在后续准备阶段才创建。
	registration := &pb.Register{CandidateConfigJson: "{}"}
	for _, route := range buildRegister(reg, "{}", nil).Routes {
		if strings.HasPrefix(route.RouteId, taskRoutePrefix) {
			registration.Routes = append(registration.Routes, route)
		}
	}
	errs = append(errs, validate.Register(registration))
	return errors.Join(errs...)
}

// OnTask starts registering a dynamic task. Task names are unique within the plugin.
//
//	p.OnTask(reminder).Handle(remind)
func (p *Plugin) OnTask[T any](declaration task.Type[T]) *taskBuilder[T] {
	return registerTask[T](&p.scope, declaration)
}

// OnTask starts registering a dynamic task. Task names are unique within the plugin.
//
//	sub.OnTask(reminder).Handle(remind)
func (s *SubPlugin) OnTask[T any](declaration task.Type[T]) *taskBuilder[T] {
	return registerTask[T](&s.scope, declaration)
}

// taskBuilder binds the callback to the task's declared parameters.
type taskBuilder[T any] struct {
	scope   *pluginScope
	handles int
	handler func(*TaskContext, T) error
}

var _ Builder[func(*TaskContext, struct{}) error] = (*taskBuilder[struct{}])(nil)

// registerTask collects a typed task handler in the shared task registry.
func registerTask[T any](scope *pluginScope, t task.Type[T]) *taskBuilder[T] {
	scope.plugin.checkRegistration()
	name := internaldecl.Task[T](t).Name()
	b := &taskBuilder[T]{scope: scope}
	scope.plugin.tasks.Pending = append(scope.plugin.tasks.Pending, func() (taskRoute, error) {
		route := taskRoute{Name: name, SubID: scope.subID}
		if b.handles != 1 || b.handler == nil {
			return route, fmt.Errorf("task %q requires exactly one non-nil Handle", name)
		}
		if _, _, err := registry.JSONType[T](); err != nil {
			return route, fmt.Errorf("task %q: %w", name, err)
		}
		typ := reflect.TypeFor[T]()
		if typ.Kind() != reflect.Struct && typ.Kind() != reflect.Map {
			return route, fmt.Errorf("task %q parameters must encode a JSON object", name)
		}
		handler := b.handler // Freeze the handler for this session.
		route.Invoke = func(c *TaskContext) error {
			// Match the invocation and decode parameters before calling the handler.
			event, inbound := c.call.event, c.call.inbound
			payload := event.GetEventPayload().GetScheduled()
			if event.GetEventType() != "scheduled" || payload == nil || payload.GetTaskName() != name || payload.GetJobId() != taskRoutePrefix+name || inbound.Target != taskRoutePrefix+name {
				c.Logger().Warn("task invocation does not match registered task", "task_name", name)
				return errcode.InvalidArgument.Errorf("task %q invocation does not match registered task", name)
			}
			var args T
			if err := registry.DecodeTaskArgs(payload.GetTaskPayloadJson(), &args); err != nil {
				c.Logger().Warn("decode task payload failed", "task_name", name, "error", err)
				return errcode.InvalidArgument.Errorf("task %q payload: %v", name, err)
			}
			return handler(c, args)
		}
		return route, nil
	})
	return b
}

// Handle binds the task callback and ends registration.
//
//	p.OnTask(reminder).Handle(remind)
//
// Run reports a missing, repeated or nil handler when collecting the task.
func (b *taskBuilder[T]) Handle(fn func(*TaskContext, T) error) {
	b.scope.plugin.checkRegistration()
	b.handles++
	b.handler = fn
}
