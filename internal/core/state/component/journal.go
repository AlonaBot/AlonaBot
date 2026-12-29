package component

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Journal 的操作名和阶段保留持久化拼写，供提交、恢复与回收共用。
const (
	JournalFirstInstall   = "first_install"
	JournalReload         = "reload"
	JournalUpdate         = "update"
	JournalRollback       = "rollback"
	JournalStarted        = "started"
	JournalStoppedOld     = "stopped_old"
	JournalCandidateReady = "candidate_ready"
	JournalPrepared       = "prepared"
	JournalFailed         = "failed"
	JournalCleaned        = "cleaned"
	JournalCommitted      = "committed"
)

// Journal 保存候选操作的身份、阶段和资源引用，供准备、清理与恢复交接。
// NewGeneration 在 started 时分配，generation 行在数据库准备完成后创建。
type Journal struct {
	OpID           string    `gorm:"column:op_id;primaryKey"`
	PluginID       string    `gorm:"column:plugin_id"`
	Kind           string    `gorm:"column:kind"` // first_install、reload、update 或 rollback。
	ExpectedOld    string    `gorm:"column:expected_old"`
	NewGeneration  string    `gorm:"column:new_generation"`
	Phase          string    `gorm:"column:phase"` // 恢复依据的阶段，从 started 到 committed 或 cleaned；合法转移见 journalTransition。
	PackageDir     string    `gorm:"column:package_dir"`
	DatabasePath   string    `gorm:"column:database_path"` // NONE 后端为空串。
	Entrypoint     string    `gorm:"column:entrypoint"`
	Version        string    `gorm:"column:version"`
	PublisherKeyID string    `gorm:"column:publisher_key_id"`
	BuildDigest    []byte    `gorm:"column:build_digest"`
	OwnsPackage    bool      `gorm:"column:owns_package"` // 只清理由本操作移动到不可变目录的程序包。
	WasRunning     bool      `gorm:"column:was_running"`
	WasEnabled     bool      `gorm:"column:was_enabled"`
	SessionID      []byte    `gorm:"column:session_id"` // 握手前为空 BLOB。
	CreatedAt      time.Time `gorm:"-"`
	UpdatedAt      time.Time `gorm:"-"`
}

// Unfinished 报告操作是否尚待提交或清理。
func (record Journal) Unfinished() bool {
	return record.Phase != JournalCommitted && record.Phase != JournalCleaned
}

const (
	journalCreatedAtColumn = "created_at"
	journalOpIDColumn      = "op_id"
)

type journalRecord struct {
	Journal         `gorm:"embedded"`
	CreatedAtMillis int64 `gorm:"column:created_at;autoCreateTime:false"`
	UpdatedAtMillis int64 `gorm:"column:updated_at;autoUpdateTime:false"`
}

// TableName 返回候选操作 Journal 使用的表名。
func (journalRecord) TableName() string { return "journal" }

// journalRow 将操作记录转换为数据库行，写入毫秒时间并统一空字节字段。
func journalRow(record Journal) journalRecord {
	if record.SessionID == nil {
		record.SessionID = []byte{}
	}
	if record.BuildDigest == nil {
		record.BuildDigest = []byte{}
	}
	return journalRecord{Journal: record, CreatedAtMillis: record.CreatedAt.UnixMilli(), UpdatedAtMillis: record.UpdatedAt.UnixMilli()}
}

// record 将数据库行中的毫秒时间还原到候选操作记录。
func (row journalRecord) record() Journal {
	row.CreatedAt = time.UnixMilli(row.CreatedAtMillis)
	row.UpdatedAt = time.UnixMilli(row.UpdatedAtMillis)
	return row.Journal
}

// journalPrecondition 构造候选操作条件不满足的协议错误。
func journalPrecondition(message string) error {
	return &validate.Error{Code: pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, Message: message}
}

// CreateJournal 登记 started 操作；创建时间由状态库生成，资源尚未获得时保留空引用。
func (s *Store) CreateJournal(ctx context.Context, record Journal) error {
	if record.OpID == "" || record.PluginID == "" || record.NewGeneration == "" || record.Phase != JournalStarted {
		return journalPrecondition("journal requires an operation, plugin, generation and started phase")
	}
	switch record.Kind {
	case JournalFirstInstall, JournalReload, JournalUpdate, JournalRollback:
	default:
		return journalPrecondition("invalid journal kind")
	}
	record.CreatedAt = time.Now()
	record.UpdatedAt = record.CreatedAt
	row := journalRow(record)
	if err := s.db.WithContext(ctx).Create(&row).Error; err != nil {
		return err
	}
	logJournal(record)
	return nil
}

// UpdateJournal 在事务中核对身份和合法阶段，连同时间写入实际持有的资源引用。
// committed 只由提交 Active 的事务写入，本入口拒绝该阶段。
func (s *Store) UpdateJournal(ctx context.Context, record Journal) error {
	changed := false
	err := database.Transaction(ctx, s.db, func(tx *gorm.DB) error {
		var previous journalRecord
		err := tx.Where(clause.Eq{Column: clause.PrimaryColumn, Value: record.OpID}).Take(&previous).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return database.ErrNotFound
		}
		if err != nil {
			return err
		}
		old := previous.Journal
		if old.PluginID != record.PluginID || old.Kind != record.Kind || old.ExpectedOld != record.ExpectedOld || old.NewGeneration != record.NewGeneration || old.WasRunning != record.WasRunning || old.WasEnabled != record.WasEnabled || old.Entrypoint != record.Entrypoint || old.Version != record.Version || old.PublisherKeyID != record.PublisherKeyID || !bytes.Equal(old.BuildDigest, record.BuildDigest) {
			return journalPrecondition("journal operation identity changed")
		}
		if !journalTransition(old.Phase, record.Phase) {
			return journalPrecondition(fmt.Sprintf("invalid journal phase transition %s to %s", old.Phase, record.Phase))
		}
		record.CreatedAt = time.UnixMilli(previous.CreatedAtMillis)
		record.UpdatedAt = time.Now()
		row := journalRow(record)
		changed = old.Phase != record.Phase
		return tx.Save(&row).Error
	})
	if err == nil && changed {
		logJournal(record)
	}
	return err
}

var nextJournalPhase = map[string]string{
	JournalStarted:        JournalStoppedOld,
	JournalStoppedOld:     JournalCandidateReady,
	JournalCandidateReady: JournalPrepared,
	JournalFailed:         JournalCleaned,
}

// journalTransition 检查 Journal 阶段的普通转移；提交仅由候选提交事务执行。
func journalTransition(from, to string) bool {
	if to == JournalCommitted || from == JournalCommitted || from == JournalCleaned {
		return false
	}
	if to == from {
		return true
	} // 同阶段可登记已取得或已释放的引用。
	if to == JournalFailed {
		return true
	}

	next, ok := nextJournalPhase[from]
	return ok && next == to
}

var journalProgress = map[string]string{
	JournalStarted:        "started preparing a candidate",
	JournalStoppedOld:     "is ready to prepare candidate resources after checking the previous runtime",
	JournalCandidateReady: "prepared the candidate resources",
	JournalPrepared:       "received a prepared candidate Session",
	JournalCommitted:      "committed the new generation",
	JournalFailed:         "marked the candidate as failed",
	JournalCleaned:        "finished cleaning up the failed candidate",
}

// logJournal 按操作记录的当前阶段记录候选进展。
func logJournal(record Journal) {
	slog.Debug(fmt.Sprintf("Operation %s for component %s %s", record.OpID, record.PluginID, journalProgress[record.Phase]), "op_id", record.OpID, "plugin_id", record.PluginID, "kind", record.Kind, "phase", record.Phase)
}

// GetJournal 读取指定操作；缺记录返回 database.ErrNotFound。
func (s *Store) GetJournal(ctx context.Context, opID string) (Journal, error) {
	var row journalRecord
	err := s.db.WithContext(ctx).Where(clause.Eq{Column: clause.PrimaryColumn, Value: opID}).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Journal{}, database.ErrNotFound
	}
	return row.record(), err
}

// Journals 按创建时间与操作 ID 排序；pluginID 为空时列出全部操作。
func (s *Store) Journals(ctx context.Context, pluginID string) ([]Journal, error) {
	db := s.db.WithContext(ctx)
	if pluginID != "" {
		db = db.Where(&journalRecord{Journal: Journal{PluginID: pluginID}})
	}
	var rows []journalRecord
	if err := db.Order(clause.OrderByColumn{Column: clause.Column{Name: journalCreatedAtColumn}}).Order(clause.OrderByColumn{Column: clause.Column{Name: journalOpIDColumn}}).Find(&rows).Error; err != nil {
		return nil, err
	}
	records := make([]Journal, 0, len(rows))
	for _, row := range rows {
		records = append(records, row.record())
	}
	return records, nil
}
