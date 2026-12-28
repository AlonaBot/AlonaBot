package sdk

import (
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/sdk/internal/expr"
	"github.com/AlonaBot/AlonaBot/sdk/permission/caller"
)

// serviceRegistry collects service declarations and their schemas in registration order.
type serviceRegistry struct {
	Services []serviceRoute
	Builders []*serviceRegistration
	Schemas  map[string][]byte
	Errs     []error
}

// serviceRoute binds a frozen descriptor and its handler.
type serviceRoute struct {
	Plugin     *Plugin
	SubID      string
	Descriptor *pb.RouteDescriptor
	// Invoke calls finish as the user's handler returns, before encoding the result.
	Invoke func(ctx serviceView, payload []byte, finish func()) ([]byte, error)
}

// toolDeclaration binds a tool name to the function that resolves its schemas at collection.
type toolDeclaration struct {
	Name    string
	Prepare func(map[string][]byte) (toolRoute, error)
}

// toolRoute binds a frozen tool descriptor and handler to its subplugin.
type toolRoute struct {
	visibleWhen Check
	SubID       string
	Descriptor  *pb.RouteDescriptor
	// Invoke calls finish as the user's handler returns, before encoding its output.
	Invoke func(ctx *ToolContext, arguments []byte, finish func()) ([]byte, error)
}

// serviceRegistration stores settings until the service is collected.
type serviceRegistration struct {
	Scope              *pluginScope
	Name, Target       string
	Stage              string // base service name for Agent hooks that accept .ID suffixes
	IDSet              bool   // true when .ID was explicitly called on an Agent hook builder
	SupportsID         bool   // true for Agent hook services whose duplicates can be disambiguated with .ID
	Encoding           pb.PayloadEncoding
	Reentrant          bool
	Optional           bool
	Priority           int32
	DeltaSchemaID      string
	DeltaSchemaVersion uint32
	Permission         caller.Condition
	Handles            int
	AfterHandle        bool
	Prepare            func() (serviceRoute, error)
}

// route freezes service schemas, the permission tree and the invocation callback.
func (b *serviceRegistration) route(inputID, outputID string, inputVersion, outputVersion uint32, invoke func(serviceView, []byte, func()) ([]byte, error)) serviceRoute {
	return serviceRoute{Plugin: b.Scope.plugin, SubID: b.Scope.subID, Descriptor: &pb.RouteDescriptor{
		RouteId: "svc." + b.Name, Kind: pb.RouteKind_ROUTE_KIND_SERVICE, DefaultEnabled: true,
		Priority: b.Priority, Permission: expr.Tree(b.Permission),
		InputSchemaId: inputID, InputSchemaVersion: inputVersion, OutputSchemaId: outputID, OutputSchemaVersion: outputVersion,
		Spec: &pb.RouteDescriptor_Service{Service: &pb.ServiceSpec{ServiceName: b.Name, Encoding: b.Encoding, Reentrant: b.Reentrant, Optional: b.Optional, DeltaSchemaId: b.DeltaSchemaID, DeltaSchemaVersion: b.DeltaSchemaVersion}},
	}, Invoke: invoke}
}

// subscriptionRegistry collects and freezes subscriptions in registration order.
type subscriptionRegistry struct {
	Pending       []func() error
	Subscriptions []subscriptionRoute
	Errs          []error
}

// subscriptionRoute binds a frozen descriptor and callback without actor permissions.
type subscriptionRoute struct {
	Plugin     *Plugin
	SubID      string
	Descriptor *pb.RouteDescriptor
	Invoke     func(*SubscriptionContext, []byte) error
}

// taskRegistry collects tasks in registration order.
type taskRegistry struct{ Pending []func() (taskRoute, error) }

// taskRoute binds a named task and its handler to a subplugin.
type taskRoute struct {
	Name, SubID string
	Invoke      func(*TaskContext) error
}

// descriptor returns the task's fixed route descriptor.
func (t taskRoute) descriptor() *pb.RouteDescriptor {
	return &pb.RouteDescriptor{RouteId: "task." + t.Name, Kind: pb.RouteKind_ROUTE_KIND_TASK, DefaultEnabled: true, Spec: &pb.RouteDescriptor_Task{Task: &pb.TaskSpec{Name: t.Name}}}
}
