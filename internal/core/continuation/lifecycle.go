package continuation

import (
	"context"

	"github.com/AlonaBot/AlonaBot/internal/core/tracing"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
)

// recordRegistration 将 Mux 步骤的结束责任交给已登记的延续。
func recordRegistration(ctx context.Context) {
	span := tracing.From(ctx)
	span.RegisterContinuation()
	span.Phase("registered", "")
}

// recordWaiting 报告同用户、同会话的等待已登记。
func recordWaiting(ctx context.Context) {
	tracing.From(ctx).Phase("waiting", "")
}

// recordMatch 在交付等待结果前记下命中的事件编号。
func recordMatch(ctx context.Context, eventID string) {
	tracing.From(ctx).Phase("matched", eventID)
}

// endParentFailure 结束因原调用失败而未启动的延续。
func endParentFailure(ctx context.Context) {
	tracing.From(ctx).End(tracing.Outcome{Status: tracing.Canceled, Reason: "parent_failed"})
}

// endSessionRelease 结束因 Session 释放而未启动的延续。
func endSessionRelease(ctx context.Context) {
	tracing.From(ctx).End(tracing.Outcome{Status: tracing.Interrupted, Reason: "session_released", UnknownEnd: true})
}

// runRegistered 结束 Mux 交接的延续步骤，保留实际调用结果并让 panic 向外传播。
func runRegistered(ctx context.Context, run func() (wire.Response, error)) {
	span := tracing.From(ctx)
	defer span.EndAborted()
	if ctx.Err() != nil {
		span.End(tracing.Outcome{Status: tracing.Canceled})
		return
	}

	span.Phase("running", "")
	result, err := run()
	span.End(tracing.Result(result, err))
}
