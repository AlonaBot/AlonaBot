// Package rpc 声明、登记、发现和调用带类型的 RPC。
//
// [Method] 支持 JSON 和 Protobuf，[Stream] 支持带确认的 JSON 增量。
// 通过 [Register] 和 [RegisterStream] 登记 Handler，调用继承有效的父请求。
package rpc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	permissionapi "github.com/AlonaBot/AlonaBot/sdk/permission"
	"google.golang.org/protobuf/proto"
)

// Access 指定服务允许的直接调用方。
type Access int

const (
	// AccessPrivate 只允许 Core 和本插件调用，作为默认访问规则。
	AccessPrivate Access = Access(registry.AccessPrivate)
	// AccessAllowlist 允许 Core、本插件和明确列出的插件调用。
	AccessAllowlist Access = Access(registry.AccessAllowlist)
	// AccessPublic 允许已激活的插件调用。
	AccessPublic Access = Access(registry.AccessPublic)
)

// Method 绑定服务目标与输入输出类型；零值无效。
type Method[In, Out any] struct {
	target   string
	encoding pb.PayloadEncoding
}

// JSON 声明 JSON 服务；调用使用完整目标，服务端可用 /name 绑定本插件身份，Schema 由生成器提供。
func JSON[In, Out any](target string) Method[In, Out] {
	return Method[In, Out]{target: target, encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_JSON}
}

// Proto 声明 Protobuf 方法，Schema 版本固定为 1；调用支持 Core 固定目标。
func Proto[In, Out proto.Message](target string) Method[In, Out] {
	return Method[In, Out]{target: target, encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF}
}

// Handler 接收有效的 RPC 上下文，允许结果与业务错误同时返回。
type Handler[In, Out any] = func(*sdk.RPCContext, In) (Out, error)

// Builder 配置方法的登记规则；Handle 结束配置，Run 汇总登记错误。
type Builder[In, Out any] struct {
	builder *registry.ServiceBuilder[*sdk.RPCContext, permissionapi.Permission]
	handler Handler[In, Out]
}

// Register 开始在插件或子插件上注册声明，运行前统一检查构建结果。
func Register[In, Out any](owner sdk.Registrar, declaration Method[In, Out]) *Builder[In, Out] {
	scope := registry.For(owner)
	scope.Check()

	// 1. 保留注册作用域，自有短名的插件归属由启动身份决定。
	target, name := declaration.target, ""
	if local, ok := strings.CutPrefix(target, "/"); ok {
		target, name = "", local
	} else {
		_, name, _ = strings.Cut(target, "/")
	}
	b := &registry.ServiceBuilder[*sdk.RPCContext, permissionapi.Permission]{Scope: &scope.ServiceScope, Target: target, Name: name, Encoding: declaration.encoding}

	// 2. 依登记顺序收集，拿到组件的生成资源后再编译 Schema。
	s := &Builder[In, Out]{builder: b}
	b.Prepare = func() (registry.Service[*sdk.RPCContext], error) {
		if b.Encoding == pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF {
			return s.prepareProto(s.handler)
		}
		return s.prepareJSON(s.handler)
	}
	scope.Services.Builders = append(scope.Services.Builders, b)
	return s
}

// prepareJSON 冻结服务的 JSON 校验器与 Handler，失败时不返回路由。
func (s *Builder[In, Out]) prepareJSON(handler Handler[In, Out]) (registry.Service[*sdk.RPCContext], error) {
	if handler == nil {
		return registry.Service[*sdk.RPCContext]{}, errors.New("handler is nil")
	}

	b := s.builder
	r := b.Scope.Services

	// 1. 解析并编译输入输出 Schema，调用时复用校验器。
	inputID, inputVersion, err := registry.JSONType[In]()
	if err != nil {
		return registry.Service[*sdk.RPCContext]{}, err
	}
	outputID, outputVersion, err := registry.JSONType[Out]()
	if err != nil {
		return registry.Service[*sdk.RPCContext]{}, err
	}
	inputID = registry.SchemaID(r.Schemas, b.Scope.Entry(), inputID)
	outputID = registry.SchemaID(r.Schemas, b.Scope.Entry(), outputID)
	inputSchema, err := registry.ResolveSchema(r.Schemas, inputID)
	if err != nil {
		return registry.Service[*sdk.RPCContext]{}, err
	}
	outputSchema, err := registry.ResolveSchema(r.Schemas, outputID)
	if err != nil {
		return registry.Service[*sdk.RPCContext]{}, err
	}

	// 2. 冻结 Handler，退出即撤销父调用；编码失败时保留已有业务错误。
	return b.Route(inputID, outputID, inputVersion, outputVersion, func(c *sdk.RPCContext, data []byte, finish func()) ([]byte, error) {
		if err := registry.ValidateJSON(inputSchema, data); err != nil {
			return nil, &sdk.Error{Code: errcode.InvalidArgument, Message: "invalid service input"}
		}
		var input In
		if err := json.Unmarshal(data, &input); err != nil {
			return nil, errors.Join(errcode.InvalidArgument.New("decode service input"), err)
		}

		out, handlerErr := func() (Out, error) {
			defer finish()
			return handler(c, input)
		}()

		encoded, err := json.Marshal(out)
		if err != nil {
			return nil, errors.Join(handlerErr, fmt.Errorf("encode service output: %w", err))
		}
		if err := registry.ValidateJSON(outputSchema, encoded); err != nil {
			c.Logger().Error("service output schema validation failed", "schema_id", outputID)
			return nil, errors.Join(handlerErr, &sdk.Error{Code: errcode.Internal, Message: "invalid service output"})
		}
		return encoded, handlerErr
	}), nil
}

// prepareProto 冻结 Protobuf Handler 及消息契约，失败时不返回路由。
func (s *Builder[In, Out]) prepareProto(handler Handler[In, Out]) (registry.Service[*sdk.RPCContext], error) {
	b := s.builder
	if handler == nil {
		return registry.Service[*sdk.RPCContext]{}, errors.New("handler is nil")
	}
	if err := registry.CheckProtoTypes[In, Out](); err != nil {
		return registry.Service[*sdk.RPCContext]{}, err
	}

	input, output := registry.NewMessage[In](), registry.NewMessage[Out]()
	return b.Route(validate.SchemaID(input), validate.SchemaID(output), registry.SchemaVersion, registry.SchemaVersion, func(c *sdk.RPCContext, data []byte, finish func()) ([]byte, error) {
		// 1. 解码符合声明的请求后才进入 Handler。
		input := registry.NewMessage[In]()
		if err := proto.Unmarshal(data, input); err != nil {
			return nil, errors.Join(errcode.InvalidArgument.New("decode service input"), err)
		}

		// 2. 在有效的父调用内执行 Handler，返回即撤销绑定。
		output, handlerErr := func() (Out, error) {
			defer finish()
			return handler(c, input.(In))
		}()

		// 3. 编码终态载荷，并保留 Handler 返回的业务错误。
		encoded, err := proto.Marshal(any(output).(proto.Message))
		if err != nil {
			return nil, errors.Join(handlerErr, fmt.Errorf("encode service output: %w", err))
		}
		return encoded, handlerErr
	}), nil
}

// Access 覆盖访问级别与允许名单副本。仅 AccessAllowlist 接受名单且要求非空，收集时校验。
func (s *Builder[In, Out]) Access(a Access, allowlist ...string) *Builder[In, Out] {
	s.checkChange()
	s.builder.Access, s.builder.Allowlist = registry.Access(a), slices.Clone(allowlist)
	return s
}

// Permission 覆盖要求的权限，可信 Actor 满足任一权限名即可；零值清除要求。
func (s *Builder[In, Out]) Permission(required permissionapi.Permission) *Builder[In, Out] {
	s.checkChange()
	s.builder.Permission = required
	return s
}

// Handle 保存 Handler 并递增登记次数；缺失、重复或 nil Handler 在收集时报告。
func (s *Builder[In, Out]) Handle(handler Handler[In, Out]) {
	s.builder.Scope.Check()
	s.builder.Handles++
	s.handler = handler
}

// checkChange 检查登记作用域并锁存 AfterHandle，供收集时报出非法修改。
func (s *Builder[In, Out]) checkChange() {
	s.builder.Scope.Check()
	if s.builder.Handles != 0 {
		s.builder.AfterHandle = true
	}
}

// Call 调用声明的方法并保留与错误同帧的有效结果。
// Handler 传入 RPCContext 或其 Context() 关联父请求；后台工作使用独立 context。
func (s Method[In, Out]) Call(ctx context.Context, in In) (Out, error) {
	var zero Out
	if s.target == "" || s.encoding == pb.PayloadEncoding_PAYLOAD_ENCODING_UNSPECIFIED {
		return zero, errcode.InvalidArgument.Errorf("invalid service declaration %q", s.target)
	}
	if _, err := registry.ActiveParent(ctx); err != nil {
		return zero, err
	}

	if s.encoding == pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF {
		if err := registry.CheckProtoTypes[In, Out](); err != nil {
			return zero, err
		}
		return registry.CallProto[In, Out](ctx, s.target, in, false)
	}
	session, err := registry.Session(ctx)
	if err != nil {
		return zero, err
	}
	return s.callJSON(ctx, session, in, "")
}

// callJSON 在指定 Session 校验并交换 JSON 载荷；streamID 非空时经流式固定端点转发。
func (s Method[In, Out]) callJSON(ctx context.Context, session *wire.Session, in In, streamID string) (Out, error) {
	// 1. 解析当前 Session 的类型身份和校验器。
	var out Out
	inputID, inputVersion, err := registry.JSONType[In]()
	if err != nil {
		return out, err
	}
	outputID, outputVersion, err := registry.JSONType[Out]()
	if err != nil {
		return out, err
	}
	_, entry, schemas := registry.Runtime(ctx)
	inputID = registry.SchemaID(schemas, entry, inputID)
	outputID = registry.SchemaID(schemas, entry, outputID)
	inputSchema, err := registry.ResolveSchema(schemas, inputID)
	if err != nil {
		return out, err
	}
	outputSchema, err := registry.ResolveSchema(schemas, outputID)
	if err != nil {
		return out, err
	}

	// 2. 只发送符合输入契约的载荷；流式模式附带接收 ID。
	encoded, err := json.Marshal(in)
	if err != nil {
		return out, errors.Join(errcode.InvalidArgument.New("encode service input"), err)
	}
	if err := registry.ValidateJSON(inputSchema, encoded); err != nil {
		// 校验器错误包含载荷原值，公开错误与日志只保留声明信息。
		registry.Logger(ctx).DebugContext(ctx, fmt.Sprintf("Input for service %s does not match schema %s", s.target, inputID), "target", s.target, "schema_id", inputID)
		return out, errcode.InvalidArgument.Errorf("invalid service input for %q", s.target)
	}
	target := s.target
	payload := wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_JSON, SchemaID: inputID, SchemaVersion: inputVersion, Bytes: encoded}
	if streamID != "" {
		request := &pb.ServiceStreamCallRequest{Target: target, StreamId: streamID, Encoding: payload.Encoding, SchemaId: inputID, SchemaVersion: inputVersion, Payload: encoded}
		payload, err = registry.EncodeProtoPayload(request)
		if err != nil {
			return out, err
		}
		target = wire.ServiceStreamCall
	}

	// 3. 独立校验终态载荷，保留同时返回的远端错误。
	response, callErr := registry.Call(ctx, session, target, payload)
	if response.SchemaID == "" {
		return out, callErr
	}
	if response.Encoding != pb.PayloadEncoding_PAYLOAD_ENCODING_JSON || response.SchemaID != outputID || response.SchemaVersion != outputVersion {
		return out, errors.Join(callErr, errcode.Internal.New("expected JSON service output"))
	}
	if err := registry.ValidateJSON(outputSchema, response.Bytes); err != nil {
		registry.Logger(ctx).DebugContext(ctx, fmt.Sprintf("Output from service %s does not match schema %s", s.target, outputID), "target", s.target, "schema_id", outputID)
		return out, errors.Join(callErr, errcode.Internal.Errorf("invalid service output for %q", s.target))
	}
	if err := json.Unmarshal(response.Bytes, &out); err != nil {
		var zero Out
		return zero, errors.Join(callErr, errcode.Internal.New("decode service output"), err)
	}
	return out, callErr
}

// Reentrant 设置重入许可；调用仍受授权与深度检查。
func (s *Builder[In, Out]) Reentrant() *Builder[In, Out] {
	s.checkChange()
	s.builder.Reentrant = true
	return s
}

// Priority 覆盖发现与执行顺序的优先级，数值越小越先。
func (s *Builder[In, Out]) Priority(priority int32) *Builder[In, Out] {
	s.checkChange()
	s.builder.Priority = priority
	return s
}

// Optional 声明调用方可在调用级错误（Unavailable、DeadlineExceeded、NotFound）时跳过本服务；跳过与否由调用方决定。
func (s *Builder[In, Out]) Optional() *Builder[In, Out] {
	s.checkChange()
	s.builder.Optional = true
	return s
}

var _ sdk.Builder[Handler[int, int]] = (*Builder[int, int])(nil)
