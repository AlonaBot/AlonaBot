package tracing

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/AlonaBot/AlonaBot/internal/core/logging"
)

// StorageStats 描述追踪库及其 WAL/SHM 文件的合计字节数与当前运行中调用数。
type StorageStats struct {
	Bytes   int64
	Running int
}

type clearRequest struct {
	logsOnly bool
	done     chan error
}

// Stats 统计追踪库文件占用并只读查询正在运行中的调用数量。
func (s *Store) Stats() (StorageStats, error) {
	path := filepath.Join(s.options.Dir, databaseName)
	var total int64
	for _, suffix := range []string{"", "-wal", "-shm"} {
		info, err := os.Stat(path + suffix)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return StorageStats{}, err
		}
		total += info.Size()
	}
	var running int64
	if err := s.reader.Table("traces").Where(eq("status", Running)).Count(&running).Error; err != nil {
		return StorageStats{}, err
	}
	return StorageStats{Bytes: total, Running: int(running)}, nil
}

// ClearLogs 清理追踪库中的日志位置与文件检查点，供清空磁盘日志文件后同步索引使用。
func (s *Store) ClearLogs(ctx context.Context) error {
	return s.submitClear(ctx, true)
}

// ClearAll 在线清空已结束的调用追踪、执行记录与日志索引并回收空闲页，保留仍在运行中的调用。
func (s *Store) ClearAll(ctx context.Context) error {
	return s.submitClear(ctx, false)
}

// submitClear 向写入协程投递清理请求并等待结果，不阻塞已停止的实例。
func (s *Store) submitClear(ctx context.Context, logsOnly bool) error {
	req := clearRequest{logsOnly: logsOnly, done: make(chan error, 1)}
	s.submit.RLock()
	if !s.accepting.Load() {
		s.submit.RUnlock()
		return errors.New("trace store is not accepting writes")
	}
	select {
	case s.clear <- req:
		s.submit.RUnlock()
	case <-s.done:
		s.submit.RUnlock()
		return errors.New("trace store stopped")
	case <-ctx.Done():
		s.submit.RUnlock()
		return ctx.Err()
	}
	select {
	case err := <-req.done:
		return err
	case <-s.done:
		return errors.New("trace store stopped")
	case <-ctx.Done():
		return ctx.Err()
	}
}

// handleClear 仅在写入协程内执行，按清理模式删表并调用 reclaim 回收磁盘空间。
func (s *Store) handleClear(req clearRequest) error {
	// 1. 仅清日志索引时同时清空 log_files，使后续新建日志文件从偏移 0 开始索引。
	if req.logsOnly {
		err := s.commit(func(tx *gorm.DB, state *captureRow) error {
			if err := tx.Exec("DELETE FROM log_locations").Error; err != nil {
				return err
			}
			if err := tx.Exec("DELETE FROM log_files").Error; err != nil {
				return err
			}
			state.LocationRevision++
			return nil
		})
		if err != nil {
			return err
		}
		if err := s.reclaim(); err != nil {
			return err
		}
		s.signalReaders()
		return nil
	}

	// 2. 清空追踪库时推进现有日志文件的检查点到当前末尾，避免磁盘上保留的旧日志被立刻重扫回库。
	diskFiles, err := logging.IndexFiles(s.options.Dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	err = s.commit(func(tx *gorm.DB, state *captureRow) error {
		if err := tx.Exec("DELETE FROM log_locations").Error; err != nil {
			return err
		}
		if err := tx.Exec("DELETE FROM capture_gaps").Error; err != nil {
			return err
		}
		if err := tx.Exec("DELETE FROM executions WHERE trace_id NOT IN (SELECT trace_id FROM traces WHERE status = ?)", Running).Error; err != nil {
			return err
		}
		if err := tx.Exec("DELETE FROM call_bindings WHERE span_id NOT IN (SELECT span_id FROM spans WHERE status = ?)", Running).Error; err != nil {
			return err
		}
		if err := tx.Exec("DELETE FROM spans WHERE status != ?", Running).Error; err != nil {
			return err
		}
		if err := tx.Exec("DELETE FROM traces WHERE status != ? AND trace_id NOT IN (SELECT trace_id FROM spans WHERE trace_id IS NOT NULL)", Running).Error; err != nil {
			return err
		}
		if err := tx.Exec("DELETE FROM log_files").Error; err != nil {
			return err
		}
		for _, f := range diskFiles {
			row := fileRow{FileID: f.Name, LocalDay: f.Day, Volume: f.Volume, NextOffset: f.Size}
			if err := tx.Table("log_files").Clauses(clause.OnConflict{UpdateAll: true}).Create(&row).Error; err != nil {
				return err
			}
		}
		state.LocationRevision++
		return nil
	})
	if err != nil {
		return err
	}
	if err := s.reclaim(); err != nil {
		return err
	}
	s.signalReaders()
	return nil
}
