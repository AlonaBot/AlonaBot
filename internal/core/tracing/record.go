package tracing

import (
	"context"
	"crypto/rand"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/shared/logscope"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
)

// RootContext 生成 Core 起点的标识，记录关闭时也保留调用关联。
func RootContext(ctx context.Context) context.Context {
	var id [validate.TraceIDLen]byte
	rand.Read(id[:])
	return wire.WithTraceID(ctx, id[:])
}

// Record 登记当前调用并按内部返回值完成步骤；返回或 panic 时恢复外层调用。
func Record[T any](ctx context.Context, step Step, run func(context.Context) T, outcome func(T) Outcome) T {
	ctx, span := start(ctx, step)
	ctx, leave := logscope.Enter(ctx)
	defer leave()
	if span == nil {
		return run(ctx)
	}
	completed := false
	defer func() {
		if !completed {
			span.EndAborted()
		}
	}()

	result := run(ctx)
	end := outcome(result)
	if end.Phase != "" {
		span.Phase(end.Phase, "")
	}
	if !span.registered.Load() || end.Status != Succeeded {
		span.End(end)
	}
	completed = true
	return result
}

// EndAborted 将尚未结束的步骤标记为异常退出，供入口的 defer 使用。
func (s *Span) EndAborted() {
	s.End(Outcome{Status: Failed, Code: pb.ErrorCode_ERROR_CODE_INTERNAL, Reason: "panic"})
}

// Go 在独立生命周期中继承调用关联，执行结束后先释放根步骤，再通知调用方收尾。
func Go(ctx, lifetime context.Context, run func(context.Context), finish func()) {
	span := From(ctx)
	lifetime = recorderFrom(ctx).Context(lifetime)
	lifetime = wire.WithTraceID(lifetime, wire.TraceBytes(ctx))
	if span != nil {
		lifetime = wire.WithCallTrace(lifetime, span)
	}
	release := span.Retain()
	go func() {
		defer finish()
		defer release()
		lifetime, leave := logscope.Enter(lifetime)
		defer leave()
		run(lifetime)
	}()
}

// ToolConfirmation 标识工具确认的等待步骤。
const ToolConfirmation = "tool.confirmation"

// CurrentStep 读取入口创建的身份字段，供平台入口判断是否已有独立步骤。
func CurrentStep(ctx context.Context) Step {
	if span := From(ctx); span != nil {
		return span.step
	}
	return Step{}
}
