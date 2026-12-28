package diagnostics

import (
	"context"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	"github.com/AlonaBot/AlonaBot/internal/core/config/apply"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
)

type projection interface {
	State(id string) string
	InstanceSchema(ctx context.Context, id string) (*configschema.Schema, error)
}

// Handler 收集运行信息并流式返回脱敏的诊断归档。
type Handler struct {
	Config     *apply.Editor
	CoreInfo   func() (version, listen string, startedAt time.Time)
	PackageDir string
	Projection projection
	Store      *state.Store
}
