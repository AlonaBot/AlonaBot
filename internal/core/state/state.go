// Package state 打开 Core 的元数据库并管理持久化状态。
//
// Open 持有数据目录的实例锁，只有成功核对连接、迁移和文件权限后才交付 Store。
// 提交 ActiveGeneration 时核对预期的旧值，拒绝陈旧候选。
//
// Secret 与配置路径随代次保存；正式 Journal 与恢复编排由管理层负责。
package state

import (
	"context"
	"errors"
	"path/filepath"
	"sync"

	"github.com/AlonaBot/AlonaBot/internal/core/state/admin"
	"github.com/AlonaBot/AlonaBot/internal/core/state/button"
	"github.com/AlonaBot/AlonaBot/internal/core/state/chat"
	"github.com/AlonaBot/AlonaBot/internal/core/state/conversation"
	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"github.com/AlonaBot/AlonaBot/internal/core/state/migration"
	"github.com/AlonaBot/AlonaBot/internal/core/state/policy"
	"github.com/AlonaBot/AlonaBot/internal/core/state/profile"
	"github.com/AlonaBot/AlonaBot/internal/core/state/schedule"
	"github.com/AlonaBot/AlonaBot/internal/oslock"
	"gorm.io/gorm"
)

// Store 持有 core.lock 并访问状态库；同一进程内只应有一个。
type Store struct {
	Admin        *admin.Store
	Button       *button.Store
	Chat         *chat.Store
	Conversation *conversation.Store
	Policy       *policy.Store
	Profile      *profile.Store
	Schedule     *schedule.Store

	db   *gorm.DB     // 单连接的状态库句柄
	lock *oslock.Lock // core.lock，Close 时释放

	// mu 保护 pluginM。
	mu      sync.Mutex
	pluginM map[string]*sync.Mutex // 逐插件管理锁，按插件 ID 惰性创建，不回收
}

// Open 先取得 core.lock，再打开（首次启动时创建）state.sqlite 并核对连接设置与 schema。
// 已存在但无法读取、不是 SQLite 或缺少 schema 的状态库一律报错，不会重建成空库。
func Open(ctx context.Context, dataDir string) (*Store, error) {
	// 1. 在打开数据库前保护数据目录并取得实例锁。
	dataDir, lock, err := database.LockDirectory(dataDir)
	if err != nil {
		return nil, err
	}

	// 2. 打开并迁移状态库；失败时释放锁。
	s, err := open(ctx, filepath.Join(dataDir, database.StateFile))
	if err != nil {
		database.LogOpenFailure(ctx, err)
		_ = lock.Unlock()
		return nil, err
	}
	s.lock = lock
	return s, nil
}

// open 迁移已核对连接设置的状态库，再检查文件权限；失败时关闭连接。
func open(ctx context.Context, path string) (*Store, error) {
	db, connection, fresh, err := database.Open(ctx, path)
	if err != nil {
		return nil, err
	}
	if err := migration.Apply(ctx, db, fresh); err != nil {
		_ = connection.Close()
		return nil, err
	}
	if err := database.CheckFilePermissions(path); err != nil {
		return nil, errors.Join(err, connection.Close())
	}
	return &Store{
		Admin:        admin.New(db),
		Button:       button.New(db),
		Chat:         chat.New(db),
		Conversation: conversation.New(db),
		Policy:       policy.New(db),
		Profile:      profile.New(db),
		Schedule:     schedule.New(db),
		db:           db,
		pluginM:      map[string]*sync.Mutex{},
	}, nil
}

// Close 关闭状态库并释放 core.lock。
func (s *Store) Close() error {
	connection, err := s.db.DB()
	if err != nil {
		return errors.Join(err, s.lock.Unlock())
	}
	return errors.Join(connection.Close(), s.lock.Unlock())
}
