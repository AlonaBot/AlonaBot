package wire

import (
	"context"
	"encoding/hex"
	"strings"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
)

type traceContextKey struct{}

// WithTraceID 绑定可信入口生成的追踪标识，后续 Session.Call 沿用该标识。
func WithTraceID(ctx context.Context, trace []byte) context.Context {
	return context.WithValue(ctx, traceContextKey{}, append([]byte(nil), trace...))
}

// TraceID 返回当前可信 RPC 的十六进制追踪标识；后台调用没有业务 trace 时返回空串。
func TraceID(ctx context.Context) string {
	return hex.EncodeToString(TraceBytes(ctx))
}

// TraceBytes 返回当前可信标识的只读字节，用于协议帧中的关联字段。
func TraceBytes(ctx context.Context) []byte {
	trace, _ := ctx.Value(traceContextKey{}).([]byte)
	return trace
}

// CallTrace 将 Core 的采集引用随已验证的父调用交给子请求。
type CallTrace interface {
	SpanID() string
	LogRecovery() (traceID, epoch string)
	BindCall(sessionID []byte, callID uint64)
	Retain() func()
	ObserveResponse(target string, response Response)
}

type callTraceKey struct{}

// WithCallTrace 保存本地采集引用，不写入协议帧。
func WithCallTrace(ctx context.Context, trace CallTrace) context.Context {
	return context.WithValue(ctx, callTraceKey{}, trace)
}

// CallTraceFrom 读取来自本地调用或可信父调用的采集引用。
func CallTraceFrom(ctx context.Context) CallTrace {
	trace, _ := ctx.Value(callTraceKey{}).(CallTrace)
	return trace
}

// LogCallIDKey 标识独立于属性组的组件调用日志字段。
const LogCallIDKey = "alonabot_call_id"

// CallLog 返回组件正在执行的入站调用标识；普通后台日志返回零值。
func CallLog(ctx context.Context) (trace string, callID uint64) {
	call, ok := ctx.Value(inboundResponseKey{}).(inboundResponse)
	if ok && call.session.opt.Local == pb.InitiatorSide_INITIATOR_SIDE_PLUGIN {
		return TraceID(ctx), call.callID
	}
	return "", 0
}

// IndependentBusiness 识别独立业务 RPC，排除自身已有独立事件语义的总线与 Adapter 投递。
func IndependentBusiness(target string) bool {
	return target != ServiceBusPublish && target != ServiceCoreAdapterDeliver &&
		target != ServiceCoreAdapterCursor && target != ServiceCoreAdapterStatus &&
		(strings.HasPrefix(target, "core.") || strings.Contains(target, "/"))
}
