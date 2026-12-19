package sdk

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	internaldecl "github.com/AlonaBot/AlonaBot/sdk/internal/declaration"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	permissionapi "github.com/AlonaBot/AlonaBot/sdk/permission"
	"github.com/AlonaBot/AlonaBot/sdk/rpc"
	"google.golang.org/protobuf/proto"
)

// RPC starts registering a service declared by rpc.JSON or rpc.Proto.
//
// Keep a health RPC private to Core and the plugin that provides it.
//
//	p.RPC(rpc.Proto[*emptypb.Empty, *wrapperspb.StringValue]("/health")).
//		Access(rpc.AccessPrivate).Handle(func(_ *sdk.RPCContext, _ *emptypb.Empty) (*wrapperspb.StringValue, error) {
//			return wrapperspb.String("ready"), nil
//		})
//
// Share a typed JSON service with a named consumer instead of opening it to every plugin.
//
//	p.RPC(rpc.JSON[TicketQuery, TicketStatus]("/ticket_status")).
//		Access(rpc.AccessAllowlist, "support-ui").Handle(func(c *sdk.RPCContext, query TicketQuery) (TicketStatus, error) {
//			return TicketStatus{}, nil
//		})
//
// See [Provide a service].
//
// [Provide a service]: https://alonabot.github.io/en/docs/advanced/services#provide
func (p *Plugin) RPC[In, Out any](declaration rpc.Method[In, Out]) *rpcBuilder[In, Out] {
	return registerRPC[In, Out](&p.scope, declaration)
}

// RPC starts registering a service declared by rpc.JSON or rpc.Proto.
//
//	method := rpc.JSON[TicketQuery, TicketStatus]("/ticket_status")
//	sub.RPC(method).Handle(func(c *sdk.RPCContext, query TicketQuery) (TicketStatus, error) {
//		return TicketStatus{}, nil
//	})
//
// See [Plugin.RPC] for more examples.
func (s *SubPlugin) RPC[In, Out any](declaration rpc.Method[In, Out]) *rpcBuilder[In, Out] {
	return registerRPC[In, Out](&s.scope, declaration)
}

// rpcHandler can return both an RPC result and a business error.
type rpcHandler[In, Out any] = func(*RPCContext, In) (Out, error)

// rpcBuilder collects service settings and binds the typed handler.
type rpcBuilder[In, Out any] struct {
	builder *serviceRegistration
	handler func(serviceView, In) (Out, error)
}

// registerRPC adds a typed RPC builder to the shared service registry.
func registerRPC[In, Out any](scope *pluginScope, declaration rpc.Method[In, Out]) *rpcBuilder[In, Out] {
	scope.plugin.checkRegistration()

	// 1. Defer ownership of local targets until the startup identity is known.
	method := internaldecl.Method[In, Out](declaration)
	target := method.Target()
	var name string
	if local, ok := strings.CutPrefix(target, "/"); ok {
		target, name = "", local
	} else {
		_, name, _ = strings.Cut(target, "/")
	}
	b := &serviceRegistration{Scope: scope, Target: target, Name: name, Encoding: method.Encoding()}

	// 2. Preserve registration order and compile schemas once build resources are available.
	s := &rpcBuilder[In, Out]{builder: b}
	b.Prepare = func() (serviceRoute, error) {
		if b.Encoding == pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF {
			return s.prepareProto(s.handler)
		}
		return s.prepareJSON(s.handler)
	}
	scope.plugin.services.Builders = append(scope.plugin.services.Builders, b)
	return s
}

// prepareJSON binds the callback and validators for the service's generated schemas.
func (s *rpcBuilder[In, Out]) prepareJSON(handler func(serviceView, In) (Out, error)) (serviceRoute, error) {
	if handler == nil {
		return serviceRoute{}, errors.New("handler is nil")
	}

	b := s.builder
	r := &b.Scope.plugin.services

	// 1. Resolve input and output validators once for all invocations.
	inputID, inputVersion, err := registry.JSONType[In]()
	if err != nil {
		return serviceRoute{}, err
	}
	outputID, outputVersion, err := registry.JSONType[Out]()
	if err != nil {
		return serviceRoute{}, err
	}
	inputID = registry.SchemaID(r.Schemas, b.Scope.plugin.binding.Entry, inputID)
	outputID = registry.SchemaID(r.Schemas, b.Scope.plugin.binding.Entry, outputID)
	inputSchema, err := bindPayloadSchema[In](b.Scope.plugin, inputID, false)
	if err != nil {
		return serviceRoute{}, err
	}
	outputSchema, err := bindPayloadSchema[Out](b.Scope.plugin, outputID, false)
	if err != nil {
		return serviceRoute{}, err
	}

	// 2. End the parent call as the handler returns, before encoding its result.
	return b.route(inputID, outputID, inputVersion, outputVersion, func(c serviceView, data []byte, finish func()) ([]byte, error) {
		if err := registry.ValidateJSON(inputSchema, data); err != nil {
			return nil, &Error{Code: errcode.InvalidArgument, Message: "invalid service input"}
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
			slog.Error("service output schema validation failed", "schema_id", outputID)
			return nil, errors.Join(handlerErr, &Error{Code: errcode.Internal, Message: "invalid service output"})
		}
		return encoded, handlerErr
	}), nil
}

// prepareProto binds the callback to its Protobuf message contract.
func (s *rpcBuilder[In, Out]) prepareProto(handler func(serviceView, In) (Out, error)) (serviceRoute, error) {
	b := s.builder
	if handler == nil {
		return serviceRoute{}, errors.New("handler is nil")
	}
	if err := registry.CheckProtoTypes[In, Out](); err != nil {
		return serviceRoute{}, err
	}

	input, output := registry.NewMessage[In](), registry.NewMessage[Out]()
	return b.route(validate.SchemaID(input), validate.SchemaID(output), registry.SchemaVersion, registry.SchemaVersion, func(c serviceView, data []byte, finish func()) ([]byte, error) {
		// 1. Decode the message before calling the handler.
		input := registry.NewMessage[In]()
		if err := proto.Unmarshal(data, input); err != nil {
			return nil, errors.Join(errcode.InvalidArgument.New("decode service input"), err)
		}

		// 2. Run the handler with the parent call bound and release that binding when it returns.
		output, handlerErr := func() (Out, error) {
			defer finish()
			return handler(c, input.(In))
		}()

		// 3. Encode the result and retain any business error.
		encoded, err := proto.Marshal(any(output).(proto.Message))
		if err != nil {
			return nil, errors.Join(handlerErr, fmt.Errorf("encode service output: %w", err))
		}
		return encoded, handlerErr
	}), nil
}

// Access sets service access and copies allowlist.
//
//	method := rpc.JSON[TicketQuery, TicketStatus]("/ticket_status")
//	p.RPC(method).Access(rpc.AccessAllowlist, "consumer").
//		Handle(func(c *sdk.RPCContext, query TicketQuery) (TicketStatus, error) {
//			return TicketStatus{}, nil
//		})
//
// A non-empty allowlist is required with rpc.AccessAllowlist. Other levels
// must omit it. Run checks the combination when collecting services.
func (s *rpcBuilder[In, Out]) Access(a rpc.Access, allowlist ...string) *rpcBuilder[In, Out] {
	s.checkChange()
	s.builder.Access, s.builder.Allowlist = registry.Access(a), slices.Clone(allowlist)
	return s
}

// Permission requires the caller's trusted actor to hold any of the listed permissions.
//
//	method := rpc.JSON[TicketQuery, TicketStatus]("/ticket_status")
//	p.RPC(method).Permission(permission.Admin).
//		Handle(func(c *sdk.RPCContext, query TicketQuery) (TicketStatus, error) {
//			return TicketStatus{}, nil
//		})
//
// A zero permission clears the requirement.
func (s *rpcBuilder[In, Out]) Permission(required permissionapi.Permission) *rpcBuilder[In, Out] {
	s.checkChange()
	s.builder.Permission = required
	return s
}

// Handle binds the service callback and ends registration.
//
//	method := rpc.JSON[TicketQuery, TicketStatus]("/ticket_status")
//	p.RPC(method).Handle(func(c *sdk.RPCContext, query TicketQuery) (TicketStatus, error) {
//		return TicketStatus{}, nil
//	})
//
// Missing, duplicate and nil handlers fail when Run collects the plugin.
func (s *rpcBuilder[In, Out]) Handle(handler rpcHandler[In, Out]) {
	if handler == nil {
		s.bind(nil)
		return
	}
	s.bind(func(c serviceView, in In) (Out, error) { return handler(&RPCContext{c}, in) })
}

// bind records the callback for validation when the plugin starts.
func (s *rpcBuilder[In, Out]) bind(handler func(serviceView, In) (Out, error)) {
	s.builder.Scope.plugin.checkRegistration()
	s.builder.Handles++
	s.handler = handler
}

// checkChange records changes after Handle for the registration validator.
func (s *rpcBuilder[In, Out]) checkChange() {
	s.builder.Scope.plugin.checkRegistration()
	if s.builder.Handles != 0 {
		s.builder.AfterHandle = true
	}
}

// Reentrant permits a callback into this service, subject to Core access and depth checks.
//
//	method := rpc.JSON[TicketQuery, TicketStatus]("/ticket_status")
//	p.RPC(method).Reentrant().Handle(func(c *sdk.RPCContext, query TicketQuery) (TicketStatus, error) {
//		return TicketStatus{}, nil
//	})
func (s *rpcBuilder[In, Out]) Reentrant() *rpcBuilder[In, Out] {
	s.checkChange()
	s.builder.Reentrant = true
	return s
}

// Priority sets discovery and execution order, with lower values first.
//
//	method := rpc.JSON[TicketQuery, TicketStatus]("/ticket_status")
//	p.RPC(method).Priority(10).Handle(func(c *sdk.RPCContext, query TicketQuery) (TicketStatus, error) {
//		return TicketStatus{}, nil
//	})
func (s *rpcBuilder[In, Out]) Priority(priority int32) *rpcBuilder[In, Out] {
	s.checkChange()
	s.builder.Priority = priority
	return s
}

// Optional lets a caller skip this service on Unavailable, DeadlineExceeded or NotFound.
//
//	method := rpc.JSON[TicketQuery, TicketStatus]("/ticket_status")
//	p.RPC(method).Optional().Handle(func(c *sdk.RPCContext, query TicketQuery) (TicketStatus, error) {
//		return TicketStatus{}, nil
//	})
func (s *rpcBuilder[In, Out]) Optional() *rpcBuilder[In, Out] {
	s.checkChange()
	s.builder.Optional = true
	return s
}

var _ Builder[rpcHandler[int, int]] = (*rpcBuilder[int, int])(nil)
