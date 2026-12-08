package profile

import (
	"context"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	columnInstance = "instance"
	columnSession  = "session"
)

// Assignment 保存实例缺省或单独指定；Session 空串表示实例缺省。
type Assignment struct {
	Instance  string `gorm:"column:instance;primaryKey"`
	Session   string `gorm:"column:session;primaryKey"`
	ProfileID string `gorm:"column:profile_id"`
}

// TableName 指定配置文件的会话指定表。
func (Assignment) TableName() string { return "profile_assignment" }

// ResolveAssignment 优先返回会话指定，其次返回实例缺省；无指定时返回空串。
func ResolveAssignment(assignments []Assignment, instance, session string) string {
	var fallback string
	for _, a := range assignments {
		if a.Instance != instance {
			continue
		}
		if a.Session == session {
			return a.ProfileID
		}
		if a.Session == "" {
			fallback = a.ProfileID
		}
	}
	return fallback
}

// Assign 原子写入或取消指定；空 profileID 取消，空 session 选择实例缺省。
func (s *Store) Assign(ctx context.Context, instance, session, profileID string) error {
	row := Assignment{Instance: instance, Session: session, ProfileID: profileID}
	if profileID == "" {
		return s.db.WithContext(ctx).Where(&Assignment{Instance: instance}).Where(clause.Eq{Column: columnSession, Value: session}).Delete(&Assignment{}).Error
	}
	return s.db.WithContext(ctx).Clauses(clause.OnConflict{UpdateAll: true}).Create(&row).Error
}

// DeleteInstanceAssignments 在实例清理事务内删除该实例的全部会话指定。
func DeleteInstanceAssignments(tx *gorm.DB, instance string) error {
	return tx.Where(&Assignment{Instance: instance}).Delete(&Assignment{}).Error
}

// DeleteSessionAssignment 在聊天删除事务内移除精确匹配的会话指定。
func DeleteSessionAssignment(tx *gorm.DB, instance, session string) error {
	return tx.Where(clause.Eq{Column: columnInstance, Value: instance}).
		Where(clause.Eq{Column: columnSession, Value: session}).Delete(&Assignment{}).Error
}
