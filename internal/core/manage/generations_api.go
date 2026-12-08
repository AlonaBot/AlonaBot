package manage

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/core/candidate"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
)

type generationSummary struct {
	ID        string    `json:"id"`
	Version   string    `json:"version"`
	CreatedAt time.Time `json:"created_at"`
	Active    bool      `json:"active"`
	HasDB     bool      `json:"has_db"`
}

// generations 返回组件的有效与保留代次，以及各代次可用的数据库状态。
func (s *Service) generations(w http.ResponseWriter, r *http.Request) {
	// 1. 在组件锁内读取保留代次、Active 和已提交的程序版本，为响应建立索引。
	id := r.PathValue("id")
	unlock := s.lock(id)
	defer unlock()
	in, err := s.installed(r.Context(), id)
	if err != nil {
		respond(w, nil, err)
		return
	}
	ids, err := s.opt.Store.Component.Retained(r.Context(), id)
	if err != nil {
		respond(w, nil, err)
		return
	}
	active, err := s.opt.Store.Component.Active(r.Context(), id)
	if err != nil {
		respond(w, nil, err)
		return
	}
	records, err := s.opt.Store.Component.Journals(r.Context(), id)
	if err != nil {
		respond(w, nil, err)
		return
	}
	versions := make(map[string]string)
	for _, record := range records {
		if record.Phase == component.JournalCommitted {
			versions[record.NewGeneration] = record.Version
		}
	}

	// 2. 为每个保留代次读取创建时间并核对受管数据库是否存在，汇总为管理响应。
	result := make([]generationSummary, 0, len(ids))
	for _, generation := range ids {
		created, err := s.opt.Store.Component.GenerationCreatedAt(r.Context(), id, generation)
		if err != nil {
			respond(w, nil, err)
			return
		}

		version, exists := versions[generation]
		// 开发组件共用固定代次，程序版本随当前开发登记更新；安装包取提交时的程序快照。
		if in.Source == component.DevelopmentSource {
			version, exists = in.Version, true
		}
		if !exists {
			respond(w, nil, fmt.Errorf("generation %s has no committed program snapshot", generation))
			return
		}

		path := s.generationDatabase(in, generation)
		_, err = os.Stat(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			respond(w, nil, err)
			return
		}
		result = append(result, generationSummary{generation, version, created, generation == active, err == nil})
	}

	respond(w, struct {
		Generations []generationSummary `json:"generations"`
	}{result}, nil)
}

// generationDatabase 按开发态或受管代次计算组件数据库路径。
func (s *Service) generationDatabase(in component.Install, generation string) string {
	if in.Source == component.DevelopmentSource {
		return filepath.Join(filepath.Dir(s.opt.Packages), "plugins", in.PluginID, "dev.sqlite")
	}
	return candidate.DatabasePath(filepath.Join(filepath.Dir(s.opt.Packages), "plugins", in.PluginID), generation)
}
