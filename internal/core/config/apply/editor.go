package apply

import (
	"context"
	"encoding/json"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	"github.com/AlonaBot/AlonaBot/internal/core/component/catalog"
	"github.com/AlonaBot/AlonaBot/internal/core/lifecycle"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/shared/concurrent"
)

type projection interface {
	State(id string) string
	DevelopmentConfig(id string) (json.RawMessage, map[string][]byte, error)
	InstanceSchemaForInstall(in component.Install) (*configschema.Schema, error)
}

type changes interface {
	Reload(ctx context.Context, id string, manualMigrationApproved bool, snapshotInput []byte) error
}

type process interface {
	Enable(ctx context.Context, id string) error
}

type activity interface {
	EnsureActive(ctx context.Context, id string, payloadBytes int64) (release func(), err error)
}

type queue interface {
	Do(ctx context.Context, apply func(context.Context) error) error
}

// Editor 负责组件配置的草稿编辑、生效与恢复。
type Editor struct {
	CodeConfig         func(string) json.RawMessage
	Activity           activity
	Catalog            *catalog.Reader
	Changes            changes
	Development        map[string]*manifest.Manifest
	Gate               *lifecycle.Gate
	Locks              *concurrent.KeyedLock[string]
	PackageDir         string
	Process            process
	Projection         projection
	Queue              queue
	RestartDevelopment func(context.Context, string) error
	PluginSession      func(string) (router.Plugin, router.Caller, bool)
	Store              *state.Store
}
