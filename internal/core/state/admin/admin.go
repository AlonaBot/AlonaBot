package admin

import (
	"context"
	"errors"

	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	credentialID          = 1
	initialAuthGeneration = 1
	columnExpiresAt       = "expires_at"
)

var errEmptySessionID = errors.New("admin session ID is required")

// Credential 保存唯一管理凭证的摘要与认证代次。
type Credential struct {
	ID                 int    `gorm:"column:id;primaryKey;autoIncrement:false"`
	TokenSHA256        []byte `gorm:"column:token_sha256"`
	AuthGeneration     int64  `gorm:"column:auth_generation"`
	UpdatedAt          int64  `gorm:"column:updated_at;autoUpdateTime:false"` // Unix 毫秒，由调用方赋值。
	CustomToken        bool   `gorm:"column:custom_token"`                    // 自定义令牌不开放本机领取。
	FirstConfigPending bool   `gorm:"column:first_config_pending"`
}

// TableName 指定管理凭证表。
func (Credential) TableName() string { return "admin_credential" }

// Session 保存管理会话的 CSRF 凭证、认证代次与固定到期时刻。
type Session struct {
	Persistent     bool   `gorm:"column:persistent"` // 浏览器关闭后是否保留 Cookie。
	SessionID      string `gorm:"column:session_id;primaryKey"`
	CSRFToken      string `gorm:"column:csrf_token"`
	AuthGeneration int64  `gorm:"column:auth_generation"`
	ExpiresAt      int64  `gorm:"column:expires_at;autoUpdateTime:false"` // Unix 毫秒，由调用方赋值
}

// TableName 指定管理会话表。
func (Session) TableName() string { return "admin_session" }

// Credential 读取唯一管理凭证；尚未初始化时返回 database.ErrNotFound。
func (s *Store) Credential(ctx context.Context) (Credential, error) {
	return readCredential(s.db.WithContext(ctx))
}

// readCredential 读取唯一管理凭据，将缺失记录映射为 database.ErrNotFound。
func readCredential(db *gorm.DB) (Credential, error) {
	var credential Credential
	err := db.Where(clause.Eq{Column: clause.PrimaryColumn, Value: credentialID}).Take(&credential).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return credential, database.ErrNotFound
	}
	return credential, err
}

// InitToken 在事务内初始化唯一凭证；已有凭证时失败。updatedAt 使用 Unix 毫秒。
func (s *Store) InitToken(ctx context.Context, digest []byte, updatedAt int64) error {
	return database.Transaction(ctx, s.db, func(tx *gorm.DB) error {
		_, err := readCredential(tx)
		if err == nil {
			return errors.New("admin token is already initialized")
		}
		if !errors.Is(err, database.ErrNotFound) {
			return err
		}
		return tx.Create(&Credential{
			ID: credentialID, TokenSHA256: digest, AuthGeneration: initialAuthGeneration, UpdatedAt: updatedAt, FirstConfigPending: true,
		}).Error
	})
}

// CompleteFirstConfig 将部署标记为已完成首次管理配置。
func (s *Store) CompleteFirstConfig(ctx context.Context) error {
	return s.db.WithContext(ctx).Model(&Credential{}).Where(&Credential{ID: credentialID}).Update("first_config_pending", false).Error
}

// ResetToken 替换摘要、递增认证代次，并在同一事务内撤销全部管理会话。
// 自定义令牌关闭首次配置和本机领取，仅首次配置时保留替换会话。
// 尚未初始化时返回 database.ErrNotFound；updatedAt 使用 Unix 毫秒。
func (s *Store) ResetToken(ctx context.Context, digest []byte, updatedAt int64, custom bool, replacement *Session) error {
	return database.Transaction(ctx, s.db, func(tx *gorm.DB) error {
		// 1. 读出当前代次，再保存新凭证。
		credential, err := readCredential(tx)
		if err != nil {
			return err
		}
		credential.TokenSHA256 = digest
		credential.AuthGeneration++
		credential.UpdatedAt = updatedAt
		credential.CustomToken = custom
		if custom {
			credential.FirstConfigPending = false
		}
		if err := tx.Save(&credential).Error; err != nil {
			return err
		}

		// 2. 和凭证替换一起提交，避免遗留旧管理会话。
		if err := tx.Session(&gorm.Session{AllowGlobalUpdate: true}).Delete(&Session{}).Error; err != nil {
			return err
		}
		if replacement != nil {
			return tx.Create(replacement).Error
		}
		return nil
	})
}

// CreateSession 在同一事务内清理 expires_at <= now 的旧会话并创建新会话。
// now 使用 Unix 毫秒；是否有效及代次是否匹配由认证方检查。
func (s *Store) CreateSession(ctx context.Context, session Session, now int64) error {
	if session.SessionID == "" {
		return errEmptySessionID
	}
	return database.Transaction(ctx, s.db, func(tx *gorm.DB) error {
		if err := tx.Where(clause.Lte{Column: clause.Column{Name: columnExpiresAt}, Value: now}).Delete(&Session{}).Error; err != nil {
			return err
		}
		return tx.Create(&session).Error
	})
}

// Session 按主键读取会话；没有记录时返回 database.ErrNotFound。
func (s *Store) Session(ctx context.Context, sessionID string) (Session, error) {
	if sessionID == "" {
		return Session{}, errEmptySessionID
	}
	var session Session
	err := s.db.WithContext(ctx).Where(clause.Eq{Column: clause.PrimaryColumn, Value: sessionID}).Take(&session).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return session, database.ErrNotFound
	}
	return session, err
}

// DeleteSession 按主键删除会话；没有记录时也成功。
func (s *Store) DeleteSession(ctx context.Context, sessionID string) error {
	if sessionID == "" {
		return errEmptySessionID
	}
	return s.db.WithContext(ctx).Where(clause.Eq{Column: clause.PrimaryColumn, Value: sessionID}).Delete(&Session{}).Error
}
