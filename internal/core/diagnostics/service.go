package diagnostics

import (
	"context"
	"encoding/json"
	"io"
	"path/filepath"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	componentstate "github.com/AlonaBot/AlonaBot/internal/core/state/component"
)

type configSchemas interface {
	Schema(ctx context.Context, id string) (json.RawMessage, error)
}

type projection interface {
	State(id string) string
	InstanceSchema(ctx context.Context, id string) (*configschema.Schema, error)
}

// Service 封装运行中 Core 收集并写出诊断归档所需的依赖。
type Service struct {
	Config     configSchemas
	CoreInfo   func() (version, listen string, startedAt time.Time)
	PackageDir string
	Projection projection
	Store      *componentstate.Store
}

// Write 从运行中的 Core 收集诊断内容并写出 zip 归档。
func (s *Service) Write(ctx context.Context, w io.Writer, opts Options) error {
	version, _, _ := s.CoreInfo()
	source := Running{
		Directory: Directory{DataDir: filepath.Dir(s.PackageDir), Version: version},
		Store:     s.Store,
		State:     s.Projection.State,
		Schema: func(ctx context.Context, id string, instance bool) ([]byte, error) {
			if instance {
				schema, err := s.Projection.InstanceSchema(ctx, id)
				if err != nil {
					return nil, err
				}
				return schema.Canonical(), nil
			}
			return s.Config.Schema(ctx, id)
		},
	}
	return Write(ctx, w, source, opts)
}
