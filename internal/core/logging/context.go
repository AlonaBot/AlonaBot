package logging

import (
	"context"
	"log/slog"
	"slices"

	"github.com/AlonaBot/AlonaBot/internal/inproc"
	"github.com/AlonaBot/AlonaBot/internal/logscope"
	"github.com/AlonaBot/AlonaBot/internal/wire"
)

type captureKey struct{}

// Capture 标识本次 Core 调用的采集者，即使关闭持久化也能区分输出。
type Capture interface {
	LogOutput() *Output
}

// WithCapture 绑定执行入口所属的采集者。
func WithCapture(ctx context.Context, capture Capture) context.Context {
	return context.WithValue(ctx, captureKey{}, capture)
}

// CaptureFrom 读取执行入口绑定的采集者，未绑定时返回 nil。
func CaptureFrom(ctx context.Context) Capture {
	capture, _ := ctx.Value(captureKey{}).(Capture)
	return capture
}

// coreOutput 读取 Core 执行入口绑定的输出。
func coreOutput(ctx context.Context) *Output {
	if capture := CaptureFrom(ctx); capture != nil {
		return capture.LogOutput()
	}
	return nil
}

// contextHandler 将默认 slog 调用送到当前 Core 或同进程组件的出口。
type contextHandler struct {
	output   *Output
	fallback slog.Handler
	bindings []func(slog.Handler) slog.Handler
	process  bool // 只有进程默认入口按登记切换 Core 出口。
}

// accepts 报告当前 Handler 可以使用的 Core 出口。
func (h *contextHandler) accepts(output *Output) bool {
	return output != nil && (output == h.output || h.process && !output.hosted)
}

// componentTarget 选择已登记的组件出口，宿主保留已收到的嵌入转发记录。
func (h *contextHandler) componentTarget(ctx context.Context) slog.Handler {
	target, source := inproc.LogHandler(ctx)
	buffered, _ := source.(*bufferedHandler)
	if buffered != nil && h.accepts(buffered.output) {
		return target
	}
	return nil
}

// target 优先沿用显式调用；默认日志从当前登记恢复所属 Core 或组件。
func (h *contextHandler) target(ctx context.Context) (slog.Handler, context.Context) {
	// 已绑定的记录携带调用身份，沿原出口转发。
	if logscope.HasBoundCall(ctx) {
		return h.fallback, ctx
	}

	// 显式上下文可指定组件出口或 Core 调用，优先于协程登记。
	if target := h.componentTarget(ctx); target != nil {
		return h.bind(target), ctx
	}
	explicit := coreOutput(ctx)
	if len(wire.TraceBytes(ctx)) != 0 || wire.CallTraceFrom(ctx) != nil {
		return h.coreTarget(explicit), ctx
	}

	// 没有登记时沿用默认出口。
	active := logscope.Current()
	if active == nil {
		return h.fallback, ctx
	}

	// 默认组件日志恢复组件出口，回调已取消时只保留来源。
	if target := h.componentTarget(active); ctx == context.Background() && target != nil {
		if active.Err() == nil {
			ctx = active
		}
		return h.bind(target), ctx
	}

	// Core 日志保留原调用到入口退出，显式来源与所属 Core 优先。
	owner := coreOutput(active)
	_, source := inproc.LogHandler(ctx)
	if !h.accepts(owner) || source != nil || (explicit != nil && explicit != owner) {
		return h.fallback, ctx
	}
	return h.coreTarget(owner), active
}

// coreTarget 选择所属 Core 的出口，自身与不可接管的出口沿用已派生的兜底 Handler。
func (h *contextHandler) coreTarget(owner *Output) slog.Handler {
	if owner == h.output || !h.accepts(owner) {
		return h.fallback
	}
	return h.bind(owner.core)
}

// bind 把派生 Logger 的属性和分组应用到选定的出口。
func (h *contextHandler) bind(target slog.Handler) slog.Handler {
	for _, bind := range h.bindings {
		target = bind(target)
	}
	return target
}

// Enabled 按实际产生日志的来源判断阈值。
func (h *contextHandler) Enabled(ctx context.Context, level slog.Level) bool {
	target, ctx := h.target(ctx)
	return target.Enabled(ctx, level)
}

// Handle 保留上下文与已有属性并写入实际来源出口。
func (h *contextHandler) Handle(ctx context.Context, record slog.Record) error {
	target, ctx := h.target(ctx)
	return target.Handle(ctx, record)
}

// WithAttrs 在派生 logger 中保留额外属性。
func (h *contextHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	derived := *h
	derived.fallback = h.fallback.WithAttrs(attrs)
	derived.bindings = append(slices.Clone(h.bindings), func(target slog.Handler) slog.Handler { return target.WithAttrs(attrs) })
	return &derived
}

// WithGroup 在派生 logger 中保留分组。
func (h *contextHandler) WithGroup(name string) slog.Handler {
	derived := *h
	derived.fallback = h.fallback.WithGroup(name)
	derived.bindings = append(slices.Clone(h.bindings), func(target slog.Handler) slog.Handler { return target.WithGroup(name) })
	return &derived
}
