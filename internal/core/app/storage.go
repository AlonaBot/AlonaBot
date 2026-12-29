package app

import (
	"context"
	"fmt"

	systemapi "github.com/AlonaBot/AlonaBot/internal/api/system"
	"github.com/AlonaBot/AlonaBot/internal/core/build"
	"github.com/AlonaBot/AlonaBot/internal/core/lifecycle"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
)

// coreStorage 组合日志输出、追踪库与构建器，实现系统设置中的存储占用查询与在线清理。
type coreStorage struct {
	core    *Core
	builder *build.Builder
	gate    *lifecycle.Gate
}

// Inspect 返回日志文件、追踪数据库和构建缓存的实时磁盘占用。
func (s *coreStorage) Inspect(_ context.Context) (systemapi.StorageSummary, error) {
	var summary systemapi.StorageSummary
	if s.core.output != nil {
		stats, err := s.core.output.FileStats()
		if err != nil {
			return summary, fmt.Errorf("inspect log files: %w", err)
		}
		summary.Logs = systemapi.StorageLogs{Bytes: stats.Bytes, Files: stats.Files}
	}
	summary.TraceDB.Enabled = s.core.traceEnabled && s.core.trace != nil
	if s.core.trace != nil {
		stats, err := s.core.trace.Stats()
		if err != nil {
			return summary, fmt.Errorf("inspect trace database: %w", err)
		}
		summary.TraceDB.Bytes = stats.Bytes
		summary.TraceDB.Running = stats.Running
	}
	if s.builder != nil {
		bytes, err := s.builder.CacheAndStagingBytes()
		if err != nil {
			return summary, fmt.Errorf("inspect build cache: %w", err)
		}
		summary.BuildCache.Bytes = bytes
	}
	if s.gate != nil {
		summary.BuildCache.Busy = s.gate.Busy()
	}
	return summary, nil
}

// Clear 按目标在线安全清理磁盘日志、追踪库或构建缓存，并返回释放字节数与最新占用。
func (s *coreStorage) Clear(ctx context.Context, target string) (systemapi.StorageClearResult, error) {
	var freed int64
	switch target {
	case systemapi.StorageTargetLogs:
		if s.core.output != nil {
			var err error
			freed, err = s.core.output.ClearFiles()
			if err != nil {
				return systemapi.StorageClearResult{}, fmt.Errorf("clear log files: %w", err)
			}
		}
		if s.core.trace != nil {
			if err := s.core.trace.ClearLogs(ctx); err != nil {
				return systemapi.StorageClearResult{}, fmt.Errorf("clear trace log index: %w", err)
			}
		}
	case systemapi.StorageTargetTraceDB:
		if s.core.trace != nil {
			before, err := s.core.trace.Stats()
			if err != nil {
				return systemapi.StorageClearResult{}, fmt.Errorf("inspect trace database before clear: %w", err)
			}
			if err := s.core.trace.ClearAll(ctx); err != nil {
				return systemapi.StorageClearResult{}, fmt.Errorf("clear trace database: %w", err)
			}
			after, err := s.core.trace.Stats()
			if err != nil {
				return systemapi.StorageClearResult{}, fmt.Errorf("inspect trace database after clear: %w", err)
			}
			freed = max(int64(0), before.Bytes-after.Bytes)
		}
	case systemapi.StorageTargetBuildCache:
		if s.builder != nil {
			var err error
			freed, _, err = s.builder.CleanBuildCache()
			if err != nil {
				return systemapi.StorageClearResult{}, err
			}
		}
	default:
		return systemapi.StorageClearResult{}, problem.Invalid("target must be logs, trace_db, or build_cache")
	}

	summary, err := s.Inspect(ctx)
	if err != nil {
		return systemapi.StorageClearResult{}, err
	}
	return systemapi.StorageClearResult{
		Target:     target,
		FreedBytes: freed,
		Storage:    summary,
	}, nil
}
