package inproc

import (
	"context"
	"log/slog"
)

type logHandlerKey struct{}

// WithLogHandler 绑定同进程组件已经确定来源的日志出口。
func WithLogHandler(ctx context.Context, handler slog.Handler) context.Context {
	return context.WithValue(ctx, logHandlerKey{}, handler)
}

// LogHandler 返回同进程上下文的组件出口，Core 自身上下文没有该绑定。
func LogHandler(ctx context.Context) slog.Handler {
	if ctx == nil {
		return nil
	}
	handler, _ := ctx.Value(logHandlerKey{}).(slog.Handler)
	return handler
}
