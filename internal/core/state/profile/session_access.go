package profile

import (
	"context"
	"database/sql"
	"slices"

	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Session 保存实例和完整会话字符串组成的身份。
type Session struct {
	Instance string `json:"instance"`
	Session  string `json:"session"`
}

// SessionAccess 保存配置文件的一份完整会话访问设置。
type SessionAccess struct {
	ProfileID string    `gorm:"column:profile_id;primaryKey"`
	Mode      string    `gorm:"column:mode"`
	Sessions  []Session `gorm:"column:sessions;serializer:json"`
}

// TableName 指定会话访问设置表。
func (SessionAccess) TableName() string { return "profile_session_access" }

// SessionAccess 返回指定配置文件的设置；无记录时返回零值。
func (s *Store) SessionAccess(ctx context.Context, id string) (SessionAccess, error) {
	return readSessionAccess(s.db.WithContext(ctx), id)
}

// readSessionAccess 查询配置文件的会话访问状态，未找到时返回零值。
func readSessionAccess(db *gorm.DB, id string) (SessionAccess, error) {
	var row SessionAccess
	err := db.Where(clause.Eq{Column: clause.PrimaryColumn, Value: id}).Find(&row).Error
	return row, err
}

// SessionProfileAccess 在同一快照内按会话指定、实例缺省、基础配置文件的顺序读取设置。
func (s *Store) SessionProfileAccess(ctx context.Context, instance, session, defaultID string) (SessionAccess, error) {
	var access SessionAccess
	err := database.Transaction(ctx, s.db, func(tx *gorm.DB) error {
		var assignments []Assignment
		if err := tx.Where(clause.Eq{Column: columnInstance, Value: instance}).
			Where(clause.IN{Column: columnSession, Values: []any{session, ""}}).Find(&assignments).Error; err != nil {
			return err
		}
		id := ResolveAssignment(assignments, instance, session)
		if id == "" {
			id = defaultID
		}
		var err error
		access, err = readSessionAccess(tx, id)
		return err
	}, &sql.TxOptions{ReadOnly: true})
	return access, err
}

// PutSessionAccess 原子替换访问模式和列表。
func (s *Store) PutSessionAccess(ctx context.Context, row SessionAccess) error {
	return s.db.WithContext(ctx).Clauses(clause.OnConflict{UpdateAll: true}).Create(&row).Error
}

// PruneInstanceAccess 移除已删除实例的会话引用，保留访问模式，空 allow 名单仍拒绝全部会话。
func PruneInstanceAccess(tx *gorm.DB, instances []string) error {
	var access []SessionAccess
	if err := tx.Find(&access).Error; err != nil {
		return err
	}
	for _, row := range access {
		before := len(row.Sessions)
		row.Sessions = slices.DeleteFunc(row.Sessions, func(session Session) bool {
			return slices.Contains(instances, session.Instance)
		})
		if len(row.Sessions) != before {
			if err := tx.Save(&row).Error; err != nil {
				return err
			}
		}
	}
	return nil
}
