package adapter

import (
	"context"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
)

type definitionsKey struct{}

// WithDefinitions 绑定已接纳事件的只读定义，供排队前固定来源。
func WithDefinitions(ctx context.Context, definitions *Definitions) context.Context {
	return context.WithValue(ctx, definitionsKey{}, definitions)
}

// EventDefinitions 取得本次 Core 调用固定的接收定义。
func EventDefinitions(ctx context.Context) *Definitions {
	definitions, _ := ctx.Value(definitionsKey{}).(*Definitions)
	return definitions
}

// Definitions 保留当前或接收 Session 的不可变资源定义。
type Definitions = validate.Definitions

// ResourceVisitor 交接同一 Schema 定位的资源节点。
type ResourceVisitor = validate.ResourceVisitor

// DefinitionProvider 返回绑定实例创建时固定的定义快照。
type DefinitionProvider interface{ Definitions() *Definitions }

// CompileDefinitions 从已校验的描述编译不可变资源定义。
func CompileDefinitions(descriptor *pb.AdapterDescriptor) (*Definitions, error) {
	return validate.CompileDefinitions(descriptor)
}

// InstanceDefinitions 返回实例创建时冻结的资源定义。
func InstanceDefinitions(instance Instance) *Definitions {
	if provider, ok := instance.(DefinitionProvider); ok {
		return provider.Definitions()
	}
	return nil
}
