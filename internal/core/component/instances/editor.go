package instances

import (
	"context"
	"encoding/json"
	"sync"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter"
	components "github.com/AlonaBot/AlonaBot/internal/core/component"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/shared/concurrent"
)

type projection interface {
	State(id string) string
	InstanceSchema(ctx context.Context, id string) (*configschema.Schema, error)
}

type instanceControl interface {
	StartInstance(ctx context.Context, id, instance string, configuration json.RawMessage) error
	StopInstance(ctx context.Context, id, instance string) error
	ForgetInstance(ctx context.Context, id, instance string) error
	InstanceStatus(ctx context.Context, id, instance string) (state, safeError string, err error)
	RecordInstanceFailure(ctx context.Context, id, instance, message string) error
	ForgetInstanceFailure(ctx context.Context, id, instance string) error
}

// Editor 负责 Adapter 实例归属、配置和启停。
type Editor struct {
	Adapters        *adapter.Registry
	Components      *components.Lifecycle
	InstanceControl instanceControl
	InstanceLock    *sync.Mutex
	Locks           *concurrent.KeyedLock[string]
	PackageDir      string
	Projection      projection
	Settings        *settings.File
	Store           *state.Store
}
