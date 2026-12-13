// Package history 管理按配置文件开启的跨插件消息归档。
//
// [Store] 串行提交实时消息、平台补拉和清除；网络调用在锁外执行。
package history

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"sync"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/profile"
	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"google.golang.org/protobuf/proto"
)

//go:embed migrations/0001_history.sql
var schema string

// Store 持有独立连接和进程内在途补拉代次。
type Store struct {
	mu          sync.Mutex
	db          *sql.DB
	settings    func(context.Context, *pb.Target) (profile.Archive, error)
	generations map[string]uint64
	gaps        map[string]writeGap
	stop        context.CancelFunc
	done        chan struct{}
}

// Open 在已有 Core 目录锁内打开归档库并独立迁移。
func Open(ctx context.Context, dir string, settings func(context.Context, *pb.Target) (profile.Archive, error)) (*Store, error) {
	path := filepath.Join(dir, "history.sqlite")
	orm, db, fresh, err := database.Open(ctx, path)
	if err != nil {
		return nil, err
	}
	if fresh {
		err = orm.WithContext(ctx).Exec(schema).Error
	} else {
		var version int
		err = db.QueryRowContext(ctx, "SELECT version FROM schema_version WHERE archive = 1").Scan(&version)
		if err == nil && version != 1 {
			err = fmt.Errorf("unsupported history version %d", version)
		}
	}
	if err == nil {
		err = database.CheckFilePermissions(path)
	}
	if err != nil {
		return nil, errors.Join(err, db.Close())
	}
	background, stop := context.WithCancel(context.Background())
	s := &Store{db: db, settings: settings, generations: make(map[string]uint64), gaps: make(map[string]writeGap), stop: stop, done: make(chan struct{})}
	go s.cleanup(background)
	return s, nil
}

// Close 在实例停止后释放归档连接。
func (s *Store) Close() error { s.stop(); <-s.done; return s.db.Close() }

// scope 将完整目标编码为无歧义的会话键。
func scope(t *pb.Target) string {
	raw, _ := json.Marshal([]string{t.AdapterId, t.AdapterInstanceId, t.AccountId, t.ChatId, t.GetThreadId()}) // 字符串数组始终可编码。
	return string(raw)
}

// cleanup 启动时和每个 UTC 日期切换时清理无人访问的会话。
func (s *Store) cleanup(ctx context.Context) {
	defer close(s.done)
	for {
		if err := s.sweep(ctx); err != nil && ctx.Err() == nil {
			slog.Error("message archive cleanup failed", "error", err)
		}
		now := time.Now().UTC()
		next := now.Truncate(24*time.Hour).AddDate(0, 0, 1)
		select {
		case <-ctx.Done():
			return
		case <-time.After(next.Sub(now)):
		}
	}
}

// sweep 先释放归档查询连接，再按当前配置逐会话清理。
func (s *Store) sweep(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, "SELECT DISTINCT session FROM messages WHERE deleted=0")
	if err != nil {
		return err
	}
	var keys []string
	for rows.Next() {
		var key string
		if err = rows.Scan(&key); err != nil {
			return errors.Join(err, rows.Close())
		}
		keys = append(keys, key)
	}
	if err = errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	for _, key := range keys {
		var fields []string
		if err = json.Unmarshal([]byte(key), &fields); err != nil {
			return err
		}
		if len(fields) != 5 {
			return errors.New("invalid archived chat identity")
		}
		t := &pb.Target{AdapterId: fields[0], AdapterInstanceId: fields[1], AccountId: fields[2], ChatId: fields[3], ThreadId: &fields[4]}
		if err = s.pruneSession(ctx, key, t); err != nil {
			return err
		}
	}
	return nil
}

// pruneSession 在单个会话的事务内执行保留策略，期间与补拉和清除互斥。
func (s *Store) pruneSession(ctx context.Context, key string, t *pb.Target) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.settings(ctx, t)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err = prune(ctx, tx, key, p); err != nil {
		return errors.Join(err, tx.Rollback())
	}
	return tx.Commit()
}

// writeGap 按会话汇总本进程的归档写入失败。
type writeGap struct {
	first, last int64
	count       uint64
}

// write 在同一事务内合并消息和执行保留策略；旧补拉只返回给调用方。
func (s *Store) write(ctx context.Context, t *pb.Target, records []*pb.HistoryRecord, edit bool, generation *uint64) (err error) {
	key := scope(t)
	s.mu.Lock()
	defer s.mu.Unlock()
	if generation != nil && *generation != s.generations[key] {
		return errors.New("history was cleared during pull")
	}
	defer func() {
		if err != nil {
			gap := s.gaps[key]
			gap.last = time.Now().UnixMilli()
			if gap.count == 0 {
				gap.first = gap.last
			}
			gap.count++
			s.gaps[key] = gap
			slog.Error("message archive write failed", "error", err)
		}
	}()
	policy, err := s.settings(ctx, t)
	if err != nil || !policy.Enabled {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for i, r := range records {
		if err = merge(ctx, tx, key, r, edit); err != nil {
			return err
		}
		if generation != nil && r.PlatformMessageId != "" {
			var deleted bool
			if err = tx.QueryRowContext(ctx, "SELECT deleted FROM messages WHERE session=? AND mid=?", key, r.PlatformMessageId).Scan(&deleted); err != nil {
				return err
			}
			if deleted {
				records[i] = &pb.HistoryRecord{PlatformMessageId: r.PlatformMessageId, Deleted: true}
			}
		}
	}
	if err = prune(ctx, tx, key, policy); err != nil {
		return err
	}
	return tx.Commit()
}

// prune 先删除过期正文，再按时间与记录键保留最新的指定条数。
func prune(ctx context.Context, tx *sql.Tx, key string, p profile.Archive) error {
	cutoff := time.Now().UTC().AddDate(0, 0, -int(p.Days)).UnixMilli()
	_, err := tx.ExecContext(ctx, "DELETE FROM messages WHERE session=? AND deleted=0 AND stamp<?", key, cutoff)
	if err != nil || p.PerSession == 0 {
		return err
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM messages WHERE id IN (SELECT id FROM messages WHERE session=? AND deleted=0 ORDER BY stamp DESC,id DESC LIMIT -1 OFFSET ?)`, key, p.PerSession)
	return err
}

// merge 保留首次入库时间和记录键，普通重复消息与编辑均无法恢复墓碑。
func merge(ctx context.Context, tx *sql.Tx, key string, r *pb.HistoryRecord, edit bool) error {
	if r.Deleted {
		_, err := tx.ExecContext(ctx, `INSERT INTO messages(session,mid,deleted) VALUES(?,?,1) ON CONFLICT(session,mid) DO UPDATE SET deleted=1,stamp=NULL,body=NULL`, key, r.PlatformMessageId)
		return err
	}
	if edit {
		var body []byte
		err := tx.QueryRowContext(ctx, "SELECT body FROM messages WHERE session=? AND mid=?", key, r.PlatformMessageId).Scan(&body)
		if err == nil {
			if body == nil {
				return nil
			}
			old := new(pb.HistoryRecord)
			if err = proto.Unmarshal(body, old); err != nil {
				return err
			}
			old.Chain = r.Chain
			r = old
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	body, err := proto.Marshal(r)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO messages(session,mid,stamp,body) VALUES(?,NULLIF(?,''),?,?) ON CONFLICT(session,mid) DO UPDATE SET body=excluded.body WHERE deleted=0 AND ?`, key, r.PlatformMessageId, r.TimeUnixMs, body, edit)
	return err
}

// clear 删除当前会话正文，提交成功后使全部在途补拉失效。
func (s *Store) clear(ctx context.Context, t *pb.Target) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := scope(t)
	if _, err := s.db.ExecContext(ctx, "DELETE FROM messages WHERE session=? AND deleted=0", key); err != nil {
		return err
	}
	s.generations[key]++
	delete(s.gaps, key)
	return nil
}
