package component

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ErrStaleConfigRevision 表示配置写入的代次或修订基线已经改变。
var ErrStaleConfigRevision = errors.New("active configuration changed; stale edit rejected")

// PutPendingConfigRevision 在同一事务中核对代次、修订并保存新客户端的 Pending。
func (s *Store) PutPendingConfigRevision(ctx context.Context, pending PendingConfig) error {
	return database.Transaction(ctx, s.db, func(tx *gorm.DB) error {
		var current pluginState
		if err := tx.Where(clause.Eq{Column: clause.PrimaryColumn, Value: pending.PluginID}).Take(&current).Error; err != nil {
			return err
		}
		if current.ActiveGeneration.String != pending.BaseGeneration {
			return ErrStaleConfigRevision
		}
		var head activeConfig
		err := tx.Where(clause.Eq{Column: clause.PrimaryColumn, Value: pending.PluginID}).Take(&head).Error
		if err != nil && (!errors.Is(err, gorm.ErrRecordNotFound) || pending.BaseGeneration != "") {
			return err
		}
		if head.Revision != pending.BaseRevision {
			return ErrStaleConfigRevision
		}
		return tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(&pendingConfig{PendingConfig: pending, UpdatedAtMillis: pending.UpdatedAt.UnixMilli()}).Error
	})
}

// ConfigRevision 保存一次成功发布的完整配置；秘密使用不可变引用。
type ConfigRevision struct {
	PluginID    string `gorm:"column:plugin_id;primaryKey"`
	Revision    uint64 `gorm:"column:revision;primaryKey;autoIncrement:false"`
	ConfigJSON  string `gorm:"column:config_json"`
	SecretPaths string `gorm:"column:secret_paths"`
	Corrections string `gorm:"column:corrections"`
}

// TableName 指定配置修订表。
func (ConfigRevision) TableName() string { return "config_revision" }

type activeConfig struct {
	PluginID     string `gorm:"column:plugin_id;primaryKey"`
	GenerationID string `gorm:"column:generation_id"`
	Revision     uint64 `gorm:"column:revision"`
}

// TableName 返回生效配置修订使用的表名。
func (activeConfig) TableName() string { return "active_config" }

// ConfigOperation 保存候选和操作结果，私有配置字段不直接进入管理响应。
type ConfigOperation struct {
	OperationID        string `gorm:"column:operation_id;primaryKey"`
	PluginID           string `gorm:"column:plugin_id"`
	BaseGeneration     string `gorm:"column:base_generation"`
	BaseRevision       uint64 `gorm:"column:base_revision"`
	Revision           uint64 `gorm:"column:revision"`
	SessionID          string `gorm:"column:session_id"`
	State              string `gorm:"column:state"`
	Mode               string `gorm:"column:mode"`
	ConfigJSON         string `gorm:"column:config_json"`
	SecretPaths        string `gorm:"column:secret_paths"`
	Corrections        string `gorm:"column:corrections"`
	ChangedPaths       string `gorm:"column:changed_paths"`
	ErrorMessage       string `gorm:"column:error_message"`
	PublicErrorMessage string `gorm:"column:public_error_message"` // 操作发生时脱敏，后续回收秘密仍可安全查询。
}

// TableName 指定配置操作表。
func (ConfigOperation) TableName() string { return "config_operation" }

// CurrentConfig 读取插件当前确认的有效修订；尚未激活时返回零修订。
func (s *Store) CurrentConfig(ctx context.Context, id string) (ConfigRevision, error) {
	var head activeConfig
	err := s.db.WithContext(ctx).Where(clause.Eq{Column: clause.PrimaryColumn, Value: id}).Take(&head).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		active, readErr := s.Active(ctx, id)
		if readErr != nil {
			return ConfigRevision{}, readErr
		}
		if active == "" {
			return ConfigRevision{PluginID: id, ConfigJSON: "{}", SecretPaths: "[]", Corrections: "[]"}, nil
		}
		return ConfigRevision{}, database.ErrNotFound
	}
	if err != nil {
		return ConfigRevision{}, err
	}
	var result ConfigRevision
	err = s.db.WithContext(ctx).Where(&ConfigRevision{PluginID: id, Revision: head.Revision}).Take(&result).Error
	return result, err
}

// EffectiveGenerationConfig 对当前代次读取有效修订，对历史或候选读取原始快照。
func (s *Store) EffectiveGenerationConfig(ctx context.Context, generationID string) (string, error) {
	var head activeConfig
	err := s.db.WithContext(ctx).Where(&activeConfig{GenerationID: generationID}).Take(&head).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return s.GenerationConfig(ctx, generationID)
	}
	if err != nil {
		return "", err
	}
	current, err := s.CurrentConfig(ctx, head.PluginID)
	return current.ConfigJSON, err
}

// EffectiveGenerationSecretPaths 返回与有效配置匹配的秘密路径。
func (s *Store) EffectiveGenerationSecretPaths(ctx context.Context, generationID string) ([]string, error) {
	var head activeConfig
	err := s.db.WithContext(ctx).Where(&activeConfig{GenerationID: generationID}).Take(&head).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return s.GenerationSecretPaths(ctx, generationID)
	}
	if err != nil {
		return nil, err
	}
	current, err := s.CurrentConfig(ctx, head.PluginID)
	if err != nil {
		return nil, err
	}
	var paths []string
	err = json.Unmarshal([]byte(current.SecretPaths), &paths)
	return paths, err
}

// activateConfig 在提交代次的事务内更新生效配置及秘密路径。
func activateConfig(tx *gorm.DB, candidate generation) error {
	var head activeConfig
	err := tx.Where(clause.Eq{Column: clause.PrimaryColumn, Value: candidate.PluginID}).Take(&head).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	var rows []generationSecretPath
	if err := tx.Where(&generationSecretPath{GenerationID: candidate.GenerationID}).Find(&rows).Error; err != nil {
		return err
	}
	paths := []string{}
	for _, row := range rows {
		paths = append(paths, row.Path)
	}
	encoded, err := json.Marshal(paths)
	if err != nil {
		return err
	}
	revision := ConfigRevision{PluginID: candidate.PluginID, Revision: head.Revision + 1, ConfigJSON: candidate.ConfigSnapshot,
		SecretPaths: string(encoded), Corrections: candidate.ConfigCorrections}
	if err := tx.Create(&revision).Error; err != nil {
		return err
	}
	head = activeConfig{PluginID: candidate.PluginID, GenerationID: candidate.GenerationID, Revision: revision.Revision}
	return tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(&head).Error
}

// SaveConfigOperation 持久化当前操作状态和原始错误。
func (s *Store) SaveConfigOperation(ctx context.Context, operation ConfigOperation) error {
	return s.db.WithContext(ctx).Save(&operation).Error
}

// CreateConfigOperation 保留全局唯一的操作身份，拒绝覆盖已有操作。
func (s *Store) CreateConfigOperation(ctx context.Context, operation ConfigOperation) error {
	return s.db.WithContext(ctx).Create(&operation).Error
}

// ConfigOperation 读取属于指定插件的操作。
func (s *Store) ConfigOperation(ctx context.Context, id, operationID string) (ConfigOperation, error) {
	var operation ConfigOperation
	err := s.db.WithContext(ctx).Where(clause.Eq{Column: clause.PrimaryColumn, Value: operationID}).Take(&operation).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return operation, database.ErrNotFound
	}
	if err != nil {
		return operation, err
	}
	if operation.PluginID != id {
		return ConfigOperation{}, database.ErrNotFound
	}
	return operation, nil
}

// ConfigOperations 返回指定插件的全部配置操作，用于恢复与引用回收。
func (s *Store) ConfigOperations(ctx context.Context, id string) ([]ConfigOperation, error) {
	var operations []ConfigOperation
	err := s.db.WithContext(ctx).Where(&ConfigOperation{PluginID: id}).Find(&operations).Error
	return operations, err
}

// CommitConfigOperation 同事务发布有效修订、确认操作并消费 Pending。
func (s *Store) CommitConfigOperation(ctx context.Context, operation ConfigOperation) error {
	return database.Transaction(ctx, s.db, func(tx *gorm.DB) error {
		var head activeConfig
		if err := tx.Where(clause.Eq{Column: clause.PrimaryColumn, Value: operation.PluginID}).Take(&head).Error; err != nil {
			return err
		}
		if head.GenerationID != operation.BaseGeneration || head.Revision != operation.BaseRevision {
			return ErrStaleGeneration
		}
		if operation.Revision != head.Revision {
			revision := ConfigRevision{PluginID: operation.PluginID, Revision: operation.Revision, ConfigJSON: operation.ConfigJSON,
				SecretPaths: operation.SecretPaths, Corrections: operation.Corrections}
			if err := tx.Create(&revision).Error; err != nil {
				return err
			}
			head.Revision = revision.Revision
			if err := tx.Save(&head).Error; err != nil {
				return err
			}
		}
		operation.State = "applied"
		if err := tx.Save(&operation).Error; err != nil {
			return err
		}
		return tx.Where(clause.Eq{Column: clause.PrimaryColumn, Value: operation.PluginID}).Delete(&pendingConfig{}).Error
	})
}

// ConfigProtectedSnapshots 返回当前修订和未完成配置操作持有的秘密引用快照。
func (s *Store) ConfigProtectedSnapshots(ctx context.Context, id string) ([][]byte, error) {
	current, err := s.CurrentConfig(ctx, id)
	if err != nil {
		return nil, err
	}
	result := [][]byte{[]byte(current.ConfigJSON)}
	operations, err := s.ConfigOperations(ctx, id)
	if err != nil {
		return nil, err
	}
	for _, op := range operations {
		if op.State != "applied" && op.State != "failed" {
			result = append(result, []byte(op.ConfigJSON))
		}
	}
	return result, nil
}

// CollectConfigRevisions 删除已脱离当前指针的修订；未完成操作独立保留其候选快照。
func (s *Store) CollectConfigRevisions(ctx context.Context, id string) error {
	current, err := s.CurrentConfig(ctx, id)
	if err != nil {
		return err
	}
	return s.db.WithContext(ctx).Where(clause.And(clause.Eq{Column: database.ColumnPluginID, Value: id}, clause.Neq{Column: "revision", Value: current.Revision})).Delete(&ConfigRevision{}).Error
}
