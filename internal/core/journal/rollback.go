package journal

import (
	"context"
	"slices"

	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
)

// rollbackSource 核对来源是已提交且保留的非 Active 代次。
func (o *Orchestrator) rollbackSource(ctx context.Context, id, generation, active string, records []component.Journal) (component.Journal, error) {
	retained, err := o.opt.Store.Retained(ctx, id)
	if err != nil {
		return component.Journal{}, err
	}
	if generation == active || !slices.Contains(retained, generation) {
		return component.Journal{}, precondition("rollback requires a retained generation other than active")
	}
	for _, record := range records {
		if record.Phase == component.JournalCommitted && record.NewGeneration == generation {
			return record, nil
		}
	}
	return component.Journal{}, precondition("retained generation has no committed program snapshot")
}
