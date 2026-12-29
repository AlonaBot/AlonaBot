package tracing

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"gorm.io/gorm"

	"github.com/AlonaBot/AlonaBot/internal/core/logging"
)

// StorageStats 描述追踪库及其 WAL/SHM 文件的合计字节数与当前运行中调用数。
type StorageStats struct {
	Bytes   int64
	Running int
}

type clearRequest struct {
	ctx    context.Context
	output *logging.Output // 非空时清理日志文件，空时清理追踪库。
	freed  int64           // 写入协程在发送结果前记录释放的字节数。
	done   chan error
}

// Stats 统计追踪库文件占用并只读查询正在运行中的调用数量。
func (s *Store) Stats() (StorageStats, error) {
	total, err := s.databaseBytes()
	if err != nil {
		return StorageStats{}, err
	}
	var running int64
	if err := s.reader.Table("traces").Where(eq("status", Running)).Count(&running).Error; err != nil {
		return StorageStats{}, err
	}
	return StorageStats{Bytes: total, Running: int(running)}, nil
}

// databaseBytes 统计 SQLite 主文件与当前存在的 WAL 和共享内存文件。
func (s *Store) databaseBytes() (int64, error) {
	path := filepath.Join(s.options.Dir, databaseName)
	var total int64
	for _, suffix := range []string{"", "-wal", "-shm"} {
		info, err := os.Stat(path + suffix)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return 0, err
		}
		total += info.Size()
	}
	return total, nil
}

// ClearLogs 在索引写入协程内切换日志分卷并重置位置，删除部分成功时也返回已释放的字节数。
func (s *Store) ClearLogs(ctx context.Context, output *logging.Output) (int64, error) {
	return s.submitClear(ctx, output)
}

// ClearAll 清理已结束的追踪、执行记录与日志索引，保留运行中的调用和磁盘日志。
func (s *Store) ClearAll(ctx context.Context) (int64, error) {
	return s.submitClear(ctx, nil)
}

// submitClear 仅在交接前允许退出。写入协程接手后须等到文件和索引处理完毕才能报告结果。
func (s *Store) submitClear(ctx context.Context, output *logging.Output) (int64, error) {
	req := &clearRequest{ctx: ctx, output: output, done: make(chan error)}
	s.submit.RLock()
	if !s.accepting.Load() {
		s.submit.RUnlock()
		return 0, errors.New("trace store is not accepting writes")
	}
	select {
	case s.clear <- req:
		s.submit.RUnlock()
		err := <-req.done
		return req.freed, err
	case <-s.done:
		s.submit.RUnlock()
		return 0, errors.New("trace store stopped")
	case <-ctx.Done():
		s.submit.RUnlock()
		return 0, ctx.Err()
	}
}

// handleClear 串行处理清理和索引回放，破坏性操作开始后即使请求取消也完成收尾。
func (s *Store) handleClear(req *clearRequest, batch []mutation) error {
	if err := req.ctx.Err(); err != nil {
		return err
	}
	if req.output != nil {
		freed, err := req.output.ClearFiles()
		req.freed = freed
		if err != nil {
			// 部分删除时沿用轮转回放，先清除消失卷的位置和检查点，保留未删除卷的进度。
			_, indexErr := s.index()
			return errors.Join(fmt.Errorf("clear log files: %w", err), indexErr)
		}
		if err := s.commit(resetLogIndex); err != nil {
			return fmt.Errorf("reset log index: %w", err)
		}
		return s.reclaim()
	}

	// 1. 清理以接单时的队列为界，先落库再判断哪些调用仍在运行。
	if err := s.flushPending(batch); err != nil {
		return err
	}
	if err := s.reconcile(); err != nil {
		return err
	}
	before, err := s.databaseBytes()
	if err != nil {
		return fmt.Errorf("measure trace database before clear: %w", err)
	}
	if err := req.ctx.Err(); err != nil {
		return err
	}

	// 2. 在处理下一次清理前计量本次释放的空间，保留回收失败时的实际结果。
	clearErr := s.clearTraces()
	after, err := s.databaseBytes()
	if err != nil {
		return errors.Join(clearErr, fmt.Errorf("measure trace database after clear: %w", err))
	}
	req.freed = max(int64(0), before-after)
	return clearErr
}

// resetLogIndex 在同一事务中使旧位置、检查点和查询游标失效。
func resetLogIndex(tx *gorm.DB, state *captureRow) error {
	if err := tx.Exec("DELETE FROM log_locations").Error; err != nil {
		return err
	}
	if err := tx.Exec("DELETE FROM log_files").Error; err != nil {
		return err
	}
	state.LocationRevision++
	return nil
}

// clearTraces 把保留日志的检查点推进到文件末尾，后续回放只索引新追加的内容。
func (s *Store) clearTraces() error {
	diskFiles, err := logging.IndexFiles(s.options.Dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	err = s.commit(func(tx *gorm.DB, state *captureRow) error {
		if err := resetLogIndex(tx, state); err != nil {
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
		for _, f := range diskFiles {
			row := fileRow{FileID: f.Name, LocalDay: f.Day, Volume: f.Volume, NextOffset: f.Size}
			if err := tx.Table("log_files").Create(&row).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	// 已结束的周期作业可能仍在等待迟到日志，清理后不再补写它们。
	for root, entries := range s.held {
		last := entries[len(entries)-1]
		if last.span == root && last.outcome.Status != "" {
			delete(s.held, root)
		}
	}
	return s.reclaim()
}
