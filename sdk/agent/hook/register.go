package hook

import (
	"github.com/AlonaBot/AlonaBot/sdk"
	"github.com/AlonaBot/AlonaBot/sdk/rpc"
)

// Builder 为修改阶段提供稳定 ID、顺序与类型化处理器。
type Builder[In, Out any] struct{ service *rpc.Builder[In, Out] }

// Priority 设置阶段内顺序，Agent 按 (priority, plugin_id, route_id) 排序。
func (b *Builder[In, Out]) Priority(p int32) *Builder[In, Out] { b.service.Priority(p); return b }

// Optional 声明允许 Agent 在调用级错误时跳过本钩子，缺省为 required。
func (b *Builder[In, Out]) Optional() *Builder[In, Out] { b.service.Optional(); return b }

// Handle 冻结当前阶段处理器，返回错误终止当前修改操作。
func (b *Builder[In, Out]) Handle(fn func(*sdk.RPCContext, In) (Out, error)) {
	b.service.Handle(fn)
}

// ObserverBuilder 为观察阶段提供稳定 ID 和顺序。
type ObserverBuilder[In any] struct {
	service *rpc.Builder[In, Observed]
}

// Priority 设置观察者顺序。
func (b *ObserverBuilder[In]) Priority(p int32) *ObserverBuilder[In] { b.service.Priority(p); return b }

// Optional 声明允许 Agent 在调用级错误时跳过本钩子，缺省为 required。
func (b *ObserverBuilder[In]) Optional() *ObserverBuilder[In] { b.service.Optional(); return b }

// Handle 登记观察者；nil 交由服务注册校验拒绝，执行错误由 Agent 记录后继续后续观察者。
func (b *ObserverBuilder[In]) Handle(fn func(*sdk.RPCContext, In) error) {
	if fn == nil {
		b.service.Handle(nil)
		return
	}
	b.service.Handle(func(c *sdk.RPCContext, in In) (Observed, error) { return Observed{}, fn(c, in) })
}

// BeforeRun 在插件或子插件内注册稳定 ID 的阶段服务。
func BeforeRun(owner sdk.Registrar, id string) *Builder[RunInput, RunPatch] {
	return &Builder[RunInput, RunPatch]{service: rpc.Register(owner, rpc.JSON[RunInput, RunPatch](localTarget("agent.hook.beforerun", id))).Access(rpc.AccessAllowlist, "@agent").Reentrant()}
}

// BeforeRequest 在插件或子插件内注册稳定 ID 的阶段服务。
func BeforeRequest(owner sdk.Registrar, id string) *Builder[RequestInput, RequestPatch] {
	return &Builder[RequestInput, RequestPatch]{service: rpc.Register(owner, rpc.JSON[RequestInput, RequestPatch](localTarget("agent.hook.beforerequest", id))).Access(rpc.AccessAllowlist, "@agent").Reentrant()}
}

// RewriteResponse 在插件或子插件内注册稳定 ID 的阶段服务。
func RewriteResponse(owner sdk.Registrar, id string) *Builder[ResponseInput, ResponsePatch] {
	return &Builder[ResponseInput, ResponsePatch]{service: rpc.Register(owner, rpc.JSON[ResponseInput, ResponsePatch](localTarget("agent.hook.rewriteresponse", id))).Access(rpc.AccessAllowlist, "@agent").Reentrant()}
}

// RewriteStream 在插件或子插件内注册稳定 ID 的阶段服务。
func RewriteStream(owner sdk.Registrar, id string) *Builder[StreamInput, StreamPatch] {
	return &Builder[StreamInput, StreamPatch]{service: rpc.Register(owner, rpc.JSON[StreamInput, StreamPatch](localTarget("agent.hook.rewritestream", id))).Access(rpc.AccessAllowlist, "@agent").Reentrant()}
}

// BeforeToolCall 在插件或子插件内注册稳定 ID 的阶段服务。
func BeforeToolCall(owner sdk.Registrar, id string) *Builder[ToolCallInput, ToolCallPatch] {
	return &Builder[ToolCallInput, ToolCallPatch]{service: rpc.Register(owner, rpc.JSON[ToolCallInput, ToolCallPatch](localTarget("agent.hook.beforetoolcall", id))).Access(rpc.AccessAllowlist, "@agent").Reentrant()}
}

// AfterToolCall 在插件或子插件内注册稳定 ID 的阶段服务。
func AfterToolCall(owner sdk.Registrar, id string) *Builder[ToolResultInput, ToolResultPatch] {
	return &Builder[ToolResultInput, ToolResultPatch]{service: rpc.Register(owner, rpc.JSON[ToolResultInput, ToolResultPatch](localTarget("agent.hook.aftertoolcall", id))).Access(rpc.AccessAllowlist, "@agent").Reentrant()}
}

// OnResponse 在插件或子插件内注册稳定 ID 的阶段服务。
func OnResponse(owner sdk.Registrar, id string) *ObserverBuilder[ResponseOutcome] {
	return &ObserverBuilder[ResponseOutcome]{service: rpc.Register(owner, rpc.JSON[ResponseOutcome, Observed](localTarget("agent.hook.onresponse", id))).Access(rpc.AccessAllowlist, "@agent").Reentrant()}
}

// AfterRun 在插件或子插件内注册稳定 ID 的阶段服务。
func AfterRun(owner sdk.Registrar, id string) *ObserverBuilder[RunOutcome] {
	return &ObserverBuilder[RunOutcome]{service: rpc.Register(owner, rpc.JSON[RunOutcome, Observed](localTarget("agent.hook.afterrun", id))).Access(rpc.AccessAllowlist, "@agent").Reentrant()}
}

// localTarget 组合阶段和钩子 ID；空 ID 留给 RPC 登记校验拒绝。
func localTarget(stage, id string) string {
	if id == "" {
		return "/"
	}
	return "/" + stage + "." + id
}

var (
	_ sdk.Builder[func(*sdk.RPCContext, RunInput) (RunPatch, error)] = (*Builder[RunInput, RunPatch])(nil)
	_ sdk.Builder[func(*sdk.RPCContext, RunOutcome) error]           = (*ObserverBuilder[RunOutcome])(nil)
)
