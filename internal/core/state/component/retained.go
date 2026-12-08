package component

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// RetainedGenerations 保留每个插件最近提交的三个代次，包含当前 Active。
const RetainedGenerations = 3

// GenerationCreatedAt 读取属于该插件的代次创建时刻，缺记录返回 database.ErrNotFound。
func (s *Store) GenerationCreatedAt(ctx context.Context, pluginID, generationID string) (time.Time, error) {
	var row generation
	err := s.db.WithContext(ctx).Where(clause.Eq{Column: clause.PrimaryColumn, Value: generationID}).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return time.Time{}, database.ErrNotFound
	}
	if err != nil {
		return time.Time{}, err
	}
	if row.PluginID != pluginID {
		return time.Time{}, database.ErrNotFound
	}
	return time.UnixMilli(row.CreatedAt).UTC(), nil
}

// Retained 读取插件最近提交的代次，按提交时间从新到旧排列。
func (s *Store) Retained(ctx context.Context, pluginID string) ([]string, error) {
	if pluginID == "" {
		return nil, database.ErrEmptyPluginID
	}
	return retained(s.db.WithContext(ctx), pluginID)
}

// retained 按提交顺序取出仍在保留范围内的已提交代次。
func retained(db *gorm.DB, pluginID string) ([]string, error) {
	var rows []generation
	if err := db.Where(&generation{PluginID: pluginID}).Find(&rows).Error; err != nil {
		return nil, err
	}
	rows = slices.DeleteFunc(rows, func(row generation) bool { return row.CommittedAt == nil })
	slices.SortFunc(rows, func(a, b generation) int {
		if order := cmp.Compare(*b.CommittedAt, *a.CommittedAt); order != 0 {
			return order
		}
		if order := cmp.Compare(b.CreatedAt, a.CreatedAt); order != 0 {
			return order
		}
		return cmp.Compare(b.GenerationID, a.GenerationID)
	})
	var ids []string
	for _, row := range rows[:min(len(rows), RetainedGenerations)] {
		ids = append(ids, row.GenerationID)
	}
	return ids, nil
}

// ReferencedGenerations 读取 Active、保留代次、Pending 基线与未完成 Journal 的代次引用。
// 调用方须串行化管理操作，覆盖读取引用和回收文件的整个过程。
func (s *Store) ReferencedGenerations(ctx context.Context, pluginID string) ([]string, error) {
	if pluginID == "" {
		return nil, database.ErrEmptyPluginID
	}
	return referencedGenerations(s.db.WithContext(ctx), pluginID)
}

// referencedGenerations 汇总受回收保护的保留代次、Active、Pending.BaseGeneration 和未完成 Journal 操作引用的代次。
func referencedGenerations(db *gorm.DB, pluginID string) ([]string, error) {
	ids, err := retained(db, pluginID)
	if err != nil {
		return nil, err
	}

	var current pluginState
	if err := db.Where(clause.Eq{Column: clause.PrimaryColumn, Value: pluginID}).Take(&current).Error; err != nil {
		return nil, err
	}
	ids = append(ids, current.ActiveGeneration.String)

	var pending pendingConfig
	err = db.Where(clause.Eq{Column: clause.PrimaryColumn, Value: pluginID}).Take(&pending).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	if err == nil {
		ids = append(ids, pending.BaseGeneration)
	}

	var operations []journalRecord
	if err := db.Where(&journalRecord{Journal: Journal{PluginID: pluginID}}).Find(&operations).Error; err != nil {
		return nil, err
	}
	for _, operation := range operations {
		if operation.Unfinished() {
			ids = append(ids, operation.ExpectedOld, operation.NewGeneration)
		}
	}

	ids = slices.DeleteFunc(ids, func(id string) bool { return id == "" })
	slices.Sort(ids)
	return slices.Compact(ids), nil
}

// CheckUnreferencedGeneration 在删除事务内复查保留引用与代次归属，代次已删除时返回 false。
func CheckUnreferencedGeneration(tx *gorm.DB, pluginID, generationID string) (bool, error) {
	ids, err := referencedGenerations(tx, pluginID)
	if err != nil {
		return false, err
	}
	if slices.Contains(ids, generationID) {
		return false, journalPrecondition("generation is protected by a retained snapshot or operation")
	}

	var row generation
	err = tx.Where(clause.Eq{Column: clause.PrimaryColumn, Value: generationID}).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if row.PluginID != pluginID {
		return false, journalPrecondition("generation belongs to a different plugin")
	}
	return true, nil
}

// DeleteGeneration 删除已在同一事务内核对的代次及其秘密路径；调用方先移除按钮引用。
func DeleteGeneration(tx *gorm.DB, generationID string) error {
	if err := tx.Where(&generationSecretPath{GenerationID: generationID}).Delete(&generationSecretPath{}).Error; err != nil {
		return err
	}
	return tx.Delete(&generation{GenerationID: generationID}).Error
}
