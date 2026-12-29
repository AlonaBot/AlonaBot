package app

import (
	"context"
	"fmt"

	"github.com/AlonaBot/AlonaBot/internal/core/build"
	"github.com/AlonaBot/AlonaBot/internal/core/lifecycle"
	"github.com/AlonaBot/AlonaBot/internal/core/storage"
)

// newCoreStorage 组合日志输出、追踪库与构建缓存为通用存储桶服务。
func newCoreStorage(core *Core, builder *build.Builder, gate *lifecycle.Gate) *storage.Service {
	return storage.New(
		storage.Bucket{
			ID: storage.BucketLogs,
			Inspect: func(context.Context) (storage.Item, error) {
				item := storage.Item{Clearable: true}
				if core.output != nil {
					stats, err := core.output.FileStats()
					if err != nil {
						return item, fmt.Errorf("inspect log files: %w", err)
					}
					files := stats.Files
					item.Bytes = stats.Bytes
					item.ItemCount = &files
				}
				return item, nil
			},
			Clear: func(ctx context.Context) (int64, error) {
				var freed int64
				if core.output != nil {
					var err error
					freed, err = core.output.ClearFiles()
					if err != nil {
						return 0, fmt.Errorf("clear log files: %w", err)
					}
				}
				if core.trace != nil {
					if err := core.trace.ClearLogs(ctx); err != nil {
						return 0, fmt.Errorf("clear trace log index: %w", err)
					}
				}
				return freed, nil
			},
		},
		storage.Bucket{
			ID: storage.BucketTraceDB,
			Inspect: func(context.Context) (storage.Item, error) {
				enabled := core.traceEnabled && core.trace != nil
				attrs := map[string]any{"enabled": enabled, "running": 0}
				item := storage.Item{Clearable: enabled, Attributes: attrs}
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
			Clear: func(ctx context.Context) (int64, error) {
				if core.trace == nil {
					return 0, nil
				}
				before, err := core.trace.Stats()
				if err != nil {
					return 0, fmt.Errorf("inspect trace database before clear: %w", err)
				}
				if err := core.trace.ClearAll(ctx); err != nil {
					return 0, fmt.Errorf("clear trace database: %w", err)
				}
				after, err := core.trace.Stats()
				if err != nil {
					return 0, fmt.Errorf("inspect trace database after clear: %w", err)
				}
				return max(int64(0), before.Bytes-after.Bytes), nil
			},
		},
		storage.Bucket{
			ID: storage.BucketBuildCache,
			Inspect: func(context.Context) (storage.Item, error) {
				item := storage.Item{Clearable: true}
				if builder != nil {
					bytes, err := builder.CacheAndStagingBytes()
					if err != nil {
						return item, fmt.Errorf("inspect build cache: %w", err)
					}
					item.Bytes = bytes
				}
				if gate != nil {
					item.Busy = gate.Busy()
				}
				return item, nil
			},
			Clear: func(context.Context) (int64, error) {
				if builder == nil {
					return 0, nil
				}
				freed, _, err := builder.CleanBuildCache()
				return freed, err
			},
		},
	)
}
