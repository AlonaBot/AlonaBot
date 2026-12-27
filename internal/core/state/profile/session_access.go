package profile

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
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
	ProfileID string
	Mode      string
	Sessions  []Session
}

// SessionAccess 返回指定配置文件的设置；无记录时返回零值。
func (s *Store) SessionAccess(ctx context.Context, id string) (SessionAccess, error) {
	return readSessionAccess(s.db.WithContext(ctx), id)
}

// readSessionAccess 查询配置文件的会话访问状态，未找到时返回零值。
func readSessionAccess(db *gorm.DB, id string) (SessionAccess, error) {
	var row Profile
	err := db.Where(clause.Eq{Column: clause.PrimaryColumn, Value: id}).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return SessionAccess{}, nil
	}
	if err != nil {
		return SessionAccess{}, err
	}
	access := SessionAccess{ProfileID: row.ID, Mode: row.SessionAccessMode}
	err = json.Unmarshal([]byte(row.SessionAccessSessions), &access.Sessions)
	return access, err
}

// sessionProfileID 在调用方的读取事务中解析会话指定与实例缺省。
func sessionProfileID(tx *gorm.DB, instance, session, defaultID string) (string, error) {
	var assignments []Assignment
	if err := tx.Where(clause.Eq{Column: columnInstance, Value: instance}).
		Where(clause.IN{Column: columnSession, Values: []any{session, ""}}).Find(&assignments).Error; err != nil {
		return "", err
	}
	id := ResolveAssignment(assignments, instance, session)
	if id == "" {
		id = defaultID
	}
	return id, nil
}

// SessionProfileAccess 在同一快照内按会话指定、实例缺省、基础配置文件的顺序读取设置。
func (s *Store) SessionProfileAccess(ctx context.Context, instance, session, defaultID string) (SessionAccess, error) {
	var access SessionAccess
	err := database.Transaction(ctx, s.db, func(tx *gorm.DB) error {
		id, err := sessionProfileID(tx, instance, session, defaultID)
		if err != nil {
			return err
		}
		access, err = readSessionAccess(tx, id)
		return err
	}, &sql.TxOptions{ReadOnly: true})
	return access, err
}

// PutSessionAccess 原子替换访问模式和列表。
func (s *Store) PutSessionAccess(ctx context.Context, access SessionAccess) error {
	encoded, err := json.Marshal(access.Sessions)
	if err != nil {
		return err
	}
	return database.Transaction(ctx, s.db, func(tx *gorm.DB) error {
		var row Profile
		if err := tx.Where(clause.Eq{Column: clause.PrimaryColumn, Value: access.ProfileID}).Take(&row).Error; err != nil {
			return err
		}
		row.SessionAccessMode = access.Mode
		row.SessionAccessSessions = string(encoded)
		return tx.Save(&row).Error
	})
}

// PruneInstanceAccess 移除已删除实例的会话引用，保留访问模式，空 allow 名单仍拒绝全部会话。
func PruneInstanceAccess(tx *gorm.DB, instances []string) error {
	var profiles []Profile
	if err := tx.Find(&profiles).Error; err != nil {
		return err
	}
	for _, row := range profiles {
		var sessions []Session
		if err := json.Unmarshal([]byte(row.SessionAccessSessions), &sessions); err != nil {
			return err
		}
		before := len(sessions)
		sessions = slices.DeleteFunc(sessions, func(session Session) bool {
			return slices.Contains(instances, session.Instance)
		})
		if len(sessions) != before {
			encoded, err := json.Marshal(sessions)
			if err != nil {
				return err
			}
			row.SessionAccessSessions = string(encoded)
			if err := tx.Save(&row).Error; err != nil {
				return err
			}
		}
	}
	return nil
}
