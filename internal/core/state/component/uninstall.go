package component

import (
	"database/sql"

	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// DisableForUninstall 停用已安装的组件，按清理范围解除 Active 引用，安装记录缺失时返回 database.ErrNotFound。
func DisableForUninstall(tx *gorm.DB, id string, clearActive bool) error {
	if err := CheckInstalled(tx, id); err != nil {
		return err
	}
	var current pluginState
	if err := tx.Where(clause.Eq{Column: clause.PrimaryColumn, Value: id}).Take(&current).Error; err != nil {
		return err
	}

	current.Enabled = false
	if clearActive {
		current.ActiveGeneration = sql.NullString{}
	}
	return tx.Save(&current).Error
}

// CheckPurge 返回待清理组件的安装记录；存在待恢复的 Journal 时拒绝清理。
func CheckPurge(db *gorm.DB, id string) (Install, error) {
	owned := clause.Eq{Column: database.ColumnPluginID, Value: id}
	var journals []journalRecord
	if err := db.Where(owned).Find(&journals).Error; err != nil {
		return Install{}, err
	}
	for _, record := range journals {
		if record.Unfinished() {
			return Install{}, journalPrecondition("candidate operation " + record.OpID + " requires recovery before purge")
		}
	}

	var installed installation
	err := db.Where(owned).Take(&installed).Error
	return installed.Install, err
}

// PurgeReferences 清除配置修订、Journal 和路由快照；预览时只列出有记录的表名。
func PurgeReferences(db *gorm.DB, id string, preview bool) ([]string, error) {
	owned := clause.Eq{Column: database.ColumnPluginID, Value: id}
	return purgeRows(db, owned, preview, &activeConfig{}, &ConfigOperation{}, &ConfigRevision{}, &journalRecord{}, &routeSnapshotRecord{})
}

// PurgeGenerations 先清除代次的秘密路径，再清除代次；预览时只列出有记录的表名。
func PurgeGenerations(db *gorm.DB, id string, preview bool) ([]string, error) {
	owned := clause.Eq{Column: database.ColumnPluginID, Value: id}
	var generations []generation
	if err := db.Where(owned).Find(&generations).Error; err != nil {
		return nil, err
	}

	var names []string
	for _, row := range generations {
		tables, err := purgeRows(db, clause.Eq{Column: columnGenerationID, Value: row.GenerationID}, preview, &generationSecretPath{})
		if err != nil {
			return nil, err
		}
		names = append(names, tables...)
	}

	tables, err := purgeRows(db, owned, preview, &generation{})
	if err != nil {
		return nil, err
	}
	return append(names, tables...), nil
}

// PurgeConfiguration 清除保留的待生效配置、秘密和 Adapter 实例授权；预览时只列出有记录的表名。
func PurgeConfiguration(db *gorm.DB, id string, preview bool) ([]string, error) {
	owned := clause.Eq{Column: database.ColumnPluginID, Value: id}
	return purgeRows(db, owned, preview, &pendingConfig{}, &Secret{}, &adapterPermission{}, &adapterRestriction{})
}

// purgeRows 按相同条件逐表删除或统计组件记录，预览只返回有记录的表名。
func purgeRows(db *gorm.DB, condition clause.Expression, preview bool, models ...interface{ TableName() string }) ([]string, error) {
	var names []string
	for _, model := range models {
		if !preview {
			if err := db.Where(condition).Delete(model).Error; err != nil {
				return nil, err
			}
			continue
		}

		var count int64
		if err := db.Model(model).Where(condition).Count(&count).Error; err != nil {
			return nil, err
		}
		if count != 0 {
			names = append(names, model.TableName())
		}
	}
	return names, nil
}

// FinishUninstall 在同一事务内完成安装身份的删除或标记，运行状态随卸载范围更新。
func FinishUninstall(tx *gorm.DB, id string, all bool) error {
	if err := tx.Where(&pluginOperation{PluginID: id}).Delete(&pluginOperation{}).Error; err != nil {
		return err
	}

	if all {
		if err := tx.Delete(&pluginRuntime{PluginID: id}).Error; err != nil {
			return err
		}
		if err := tx.Delete(&pluginState{PluginID: id}).Error; err != nil {
			return err
		}
		return tx.Where(clause.Eq{Column: clause.PrimaryColumn, Value: id}).Delete(&installation{}).Error
	}

	var installed installation
	if err := tx.Where(clause.Eq{Column: clause.PrimaryColumn, Value: id}).Take(&installed).Error; err != nil {
		return err
	}
	if installed.Role == RolePlugin || installed.Role == RoleAgent {
		if err := tx.Model(&pluginRuntime{PluginID: id}).Select("*").Updates(stoppedRuntime("uninstalled")).Error; err != nil {
			return err
		}
	}
	installed.Uninstalled = true
	return tx.Save(&installed).Error
}
