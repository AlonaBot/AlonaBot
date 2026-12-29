package app

import (
	"context"
	"fmt"

	"github.com/AlonaBot/AlonaBot/internal/core/build"
	"github.com/AlonaBot/AlonaBot/internal/core/lifecycle"
	"github.com/AlonaBot/AlonaBot/internal/core/storage"
)

// newCoreStorage 按启动时启用的文件输出和追踪库登记清理操作。
func newCoreStorage(core *Core, builder *build.Builder, gate *lifecycle.Gate) *storage.Service {
	logs := storage.Bucket{
		ID: storage.BucketLogs,
		Inspect: func(context.Context) (storage.Item, error) {
			stats, err := core.output.FileStats()
			if err != nil {
				return storage.Item{}, fmt.Errorf("inspect log files: %w", err)
			}
			return storage.Item{Bytes: stats.Bytes, ItemCount: &stats.Files}, nil
		},
	}
	if core.traceEnabled {
		logs.Clear = func(ctx context.Context) (int64, error) {
			if core.trace != nil {
				return core.trace.ClearLogs(ctx, core.output)
			}
			return core.output.ClearFiles()
		}
	}

	traces := storage.Bucket{
		ID: storage.BucketTraceDB,
		Inspect: func(context.Context) (storage.Item, error) {
			attrs := map[string]any{"enabled": core.trace != nil, "running": 0}
			item := storage.Item{Attributes: attrs}
			if core.trace != nil {
				stats, err := core.trace.Stats()
				if err != nil {
					return item, fmt.Errorf("inspect trace database: %w", err)
				}
				item.Bytes = stats.Bytes
				attrs["running"] = stats.Running
			}
			return item, nil
		},
	}
	if core.trace != nil {
		traces.Clear = core.trace.ClearAll
	}

	cache := storage.Bucket{
		ID: storage.BucketBuildCache,
		Inspect: func(context.Context) (storage.Item, error) {
			bytes, err := builder.CacheAndStagingBytes()
			if err != nil {
				return storage.Item{}, fmt.Errorf("inspect build cache: %w", err)
			}
			return storage.Item{Bytes: bytes, Busy: gate.Busy()}, nil
		},
		Clear: func(context.Context) (int64, error) {
			freed, _, err := builder.CleanBuildCache()
			return freed, err
		},
	}
	return storage.New(logs, traces, cache)
}
