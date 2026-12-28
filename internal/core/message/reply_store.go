package message

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/libtnb/sqlite"
	"google.golang.org/protobuf/proto"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

const replyDatabase = "reply.sqlite"

//go:embed sql/reply.sql
var replySchema string

type storedReply struct {
	Session   string `gorm:"column:session;primaryKey"`    // JSON 编码的 Caller，绑定原插件代次与 Session。
	TargetKey string `gorm:"column:target_key;primaryKey"` // JSON 编码的完整目标和消息键，保留话题是否省略。
	Prefix    string `gorm:"column:prefix"`
	Mention   []byte `gorm:"column:mention"`
}

// TableName 返回 Session 回复修饰关联的运行期表名。
func (storedReply) TableName() string { return "reply_decoration" }

// Open 在持有 Core 实例锁时创建本次运行的关联库，清理上次 Session 遗留的数据。
// 连接只保留 SQLite 有界页缓存，历史消息按键查询；现有 Core 状态库保持独立。
func (s *ReplyTracker) Open(dir string, resolve func(context.Context, *pb.Target) (settings.Reply, error)) error {
	// 1. 移除上次运行的关联库及辅助文件，确保新 Session 不继承旧关联。
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create reply runtime directory: %w", err)
	}
	path := filepath.Join(dir, replyDatabase)
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		if err := os.Remove(path + suffix); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("remove previous reply database: %w", err)
		}
	}

	// 2. 以独占文件和单连接初始化本次运行的关联库，成功后才供消息服务使用。
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("create reply database: %w", err)
	}
	if err := file.Close(); err != nil {
		return err
	}

	uri := (&url.URL{Scheme: "file", Path: path}).String()
	db, err := gorm.Open(sqlite.Open(uri), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		return fmt.Errorf("open reply database: %w", err)
	}
	conn, err := db.DB()
	if err != nil {
		return err
	}
	conn.SetMaxOpenConns(1)
	conn.SetMaxIdleConns(1)

	if err := db.Exec(replySchema).Error; err != nil {
		return errors.Join(fmt.Errorf("initialize reply database: %w", err), conn.Close())
	}
	s.db = db
	s.resolve = resolve
	return nil
}

// Close 释放运行期回复数据库连接；调用者先排空消息与观察任务。
func (s *ReplyTracker) Close() error {
	if s.db == nil {
		return nil
	}
	conn, err := s.db.DB()
	if err != nil {
		return err
	}
	return conn.Close()
}

// replySessionKey 将调用方身份编码为回复存储的 Session 键。
func replySessionKey(c router.Caller) string {
	data, _ := json.Marshal(c) // Caller 只含 string 字段。
	return string(data)
}

// storedReplyKey 构造 Session 和完整消息目标的联合键，区分缺失和显式为空的话题。
func storedReplyKey(c router.Caller, key replyKey) storedReply {
	data, _ := json.Marshal([]any{key.adapter, key.instance, key.account, key.chat, key.thread, key.threadPresent, key.message})
	return storedReply{Session: replySessionKey(c), TargetKey: string(data)}
}

// deleteReplies 删除指定 Session 的持久化修饰，存储未打开时直接返回。
func (s *ReplyTracker) deleteReplies(c router.Caller) error {
	if s.db == nil {
		return nil
	}
	return s.db.WithContext(context.Background()).Where(&storedReply{Session: replySessionKey(c)}).Delete(&storedReply{}).Error
}

// saveReply 插入或更新对应回执的回复修饰，存储未打开时返回错误。
func (s *ReplyTracker) saveReply(row *storedReply) error {
	if s.db == nil {
		return errors.New("reply database is not open")
	}
	return s.db.Clauses(clause.OnConflict{UpdateAll: true}).Create(row).Error
}

// readReply 在 Session 锁内读取修饰。缺少关联时沿用编辑请求的原文。
func (s *ReplyTracker) readReply(row storedReply, decoration *replyDecoration) error {
	if s.db == nil {
		return errors.New("reply database is not open")
	}
	err := s.db.Where(&row).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read reply decoration: %w", err)
	}
	decoration.prefix = row.Prefix
	if len(row.Mention) == 0 {
		return nil
	}
	decoration.mention = &pb.MentionSegment{}
	if err := proto.Unmarshal(row.Mention, decoration.mention); err != nil {
		return fmt.Errorf("decode reply mention: %w", err)
	}
	return nil
}
