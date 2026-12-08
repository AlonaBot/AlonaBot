package inproc

import (
	"context"
	"log/slog"
)

type logHandlerKey struct{}

type logDestination struct {
	handler slog.Handler
	source  slog.Handler
}

// WithLogHandler 绑定组件日志出口与 Core 提供给组件的原始 Handler。
func WithLogHandler(ctx context.Context, handler, source slog.Handler) context.Context {
	return context.WithValue(ctx, logHandlerKey{}, logDestination{handler: handler, source: source})
}

// LogHandler 返回同进程组件出口与其原始 Handler。未绑定时两者均为 nil。
func LogHandler(ctx context.Context) (handler, source slog.Handler) {
	if ctx == nil {
		return nil, nil
	}
	destination, _ := ctx.Value(logHandlerKey{}).(logDestination)
	return destination.handler, destination.source
}
