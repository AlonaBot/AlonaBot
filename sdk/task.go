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

// collectTasks rebuilds the task registry and subplugin ownership index and aggregates task registration errors.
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
	// Validate only task routes here. The HTTP listener address is assigned later during preparation.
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
// Register a handler for the typed arguments stored with each reminder.
//
//	p.OnTask(reminder).Handle(func(c *sdk.TaskContext, args ReminderArgs) error {
//		_, err := c.SendTo(args.Chat, message.Text(args.Text))
//		return err
//	})
//
// Declare the task with [task.Task]. SDK registration requires T to be a named,
// non-generic struct or map. Build-time schema generation also requires T to be
// declared at package scope and encode as a JSON object. Map keys must have
// underlying type string and no custom JSON or text codec.
//
// See [User-created tasks].
//
// [User-created tasks]: https://alonabot.github.io/en/docs/advanced/schedule#user-created-tasks
func (p *Plugin) OnTask[T any](declaration task.Type[T]) *taskBuilder[T] {
	return registerTask[T](&p.scope, declaration)
}

// OnTask starts registering a dynamic task owned by this subplugin.
//
//	reminder := task.Task[ReminderArgs]("reminder")
//	sub.OnTask(reminder).Handle(func(c *sdk.TaskContext, args ReminderArgs) error {
//		_, err := c.SendTo(args.Chat, message.Text(args.Text))
//		return err
//	})
//
// See [Plugin.OnTask] for task name and parameter requirements.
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
	// 1. Capture the declared name and queue the builder for collection.
	scope.plugin.checkRegistration()
	name := internaldecl.Task[T](t).Name()
	b := &taskBuilder[T]{scope: scope}
	scope.plugin.tasks.Pending = append(scope.plugin.tasks.Pending, func() (taskRoute, error) {
		// 2. Require one handler and an argument type that represents a JSON object.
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

		if scope.plugin.binding.Resources.InferSchemas {
			if _, err := registry.InferPayloadSchema(typ, true); err != nil {
				return route, fmt.Errorf("task %q: %w", name, err)
			}
		}

		// 3. Freeze the callback and validate each scheduled event before decoding its arguments.
		handler := b.handler // Freeze the handler for this Session.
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
//	reminder := task.Task[ReminderArgs]("reminder")
//	p.OnTask(reminder).Handle(func(c *sdk.TaskContext, args ReminderArgs) error {
//		_, err := c.SendTo(args.Chat, message.Text(args.Text))
//		return err
//	})
//
// Run reports a missing, repeated or nil handler when collecting the task.
// See [Plugin.OnTask] for the requirements on T.
func (b *taskBuilder[T]) Handle(fn func(*TaskContext, T) error) {
	b.scope.plugin.checkRegistration()
	b.handles++
	b.handler = fn
}
