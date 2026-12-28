package instances

import (
	"context"
	"sync"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	adapterconfig "github.com/AlonaBot/AlonaBot/internal/core/component/instances"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/shared/concurrent"
)

type projection interface {
	InstanceSchema(ctx context.Context, id string) (*configschema.Schema, error)
}

type instanceControl interface {
	InstanceStatus(ctx context.Context, id, instance string) (state, safeError string, err error)
}

// Handler 按 Adapter 包和实例名提交账号配置及启停操作。
type Handler struct {
	InstanceControl instanceControl
	InstanceEditor  *adapterconfig.Editor
	InstanceLock    *sync.Mutex
	Locks           *concurrent.KeyedLock[string]
	Projection      projection
	Settings        *settings.File
	Store           *state.Store
}
