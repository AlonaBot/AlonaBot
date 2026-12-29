package component

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
)

// Generation 描述组件保留代次的版本、创建时间、激活标记与受管数据库状态。
type Generation struct {
	ID        string    `json:"id"`
	Version   string    `json:"version"`
	CreatedAt time.Time `json:"created_at"`
	Active    bool      `json:"active"`
	HasDB     bool      `json:"has_db"`
}

// Generations 返回组件的有效与保留代次，以及各代次可用的数据库状态。
func (s *Inventory) Generations(ctx context.Context, id string) (result []Generation, err error) {
	defer problem.Finish(&err)

	// 1. 在组件锁内读取保留代次、Active 和已提交的程序版本，为响应建立索引。
	unlock := s.Locks.Lock(id)
	defer unlock()
	in, err := s.Catalog.Installed(ctx, id)
	if err != nil {
		return nil, err
	}
	ids, err := s.Catalog.Records.Retained(ctx, id)
	if err != nil {
		return nil, err
	}
	active, err := s.Catalog.Records.Active(ctx, id)
	if err != nil {
		return nil, err
	}
	records, err := s.Catalog.Records.Journals(ctx, id)
	if err != nil {
		return nil, err
	}
	versions := make(map[string]string)
	for _, record := range records {
		if record.Phase == component.JournalCommitted {
			versions[record.NewGeneration] = record.Version
		}
	}

	// 2. 为每个保留代次读取创建时间并核对受管数据库是否存在，汇总为管理响应。
	result = make([]Generation, 0, len(ids))
	for _, generation := range ids {
		created, err := s.Catalog.Records.GenerationCreatedAt(ctx, id, generation)
		if err != nil {
			return nil, err
		}

		version, exists := versions[generation]
		// 开发组件共用固定代次，程序版本随当前开发登记更新；安装包取提交时的程序快照。
		if in.Source == component.DevelopmentSource {
			version, exists = in.Version, true
		}
		if !exists {
			return nil, fmt.Errorf("generation %s has no committed program snapshot", generation)
		}

		path := s.Catalog.GenerationDatabase(in, generation)
		_, err = os.Stat(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		result = append(result, Generation{ID: generation, Version: version, CreatedAt: created, Active: generation == active, HasDB: err == nil})
	}
	return result, nil
}
