package tracing

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/core/logging"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
)

func TestStoreClearAllAndClearLogs(t *testing.T) {
	dir := t.TempDir()
	out, err := logging.Open(logging.Options{Format: logging.FormatJSON, Stderr: os.Stderr, BufferRecords: 16})
	if err != nil {
		t.Fatalf("open logging: %v", err)
	}
	defer func() { _ = out.Close() }()

	opt := logging.FileOptions{
		Dir:        dir,
		MaxSize:    logging.DefaultMaxFileSize,
		MaxTotal:   logging.DefaultMaxTotalSize,
		MaxAgeDays: logging.DefaultMaxAgeDays,
	}
	if err := out.EnableFile(opt); err != nil {
		t.Fatalf("enable log file: %v", err)
	}
	out.Logger().Info("initial log entry for storage clear test")

	store, err := Open(opt, func() Retention {
		return Retention{Execution: 7, Body: 7, Preview: 7}
	}, func(err error) {
		t.Errorf("trace store error: %v", err)
	})
	if err != nil {
		t.Fatalf("open trace store: %v", err)
	}
	defer func() { _ = store.Close() }()

	// 1. 写入一条已完成记录与一条运行中记录。
	baseCtx := Recorder{Store: store, Output: out}.Context(context.Background())
	_, finished := start(wire.WithTraceID(baseCtx, []byte("trace-done-00001")), Step{
		Root: true, Category: Command, Operation: "cmd.done", Name: "done", Source: "core", Target: "demo",
	})
	finished.finish(Outcome{Status: Succeeded})

	_, running := start(wire.WithTraceID(baseCtx, []byte("trace-running-02")), Step{
		Root: true, Category: Command, Operation: "cmd.running", Name: "running", Source: "core", Target: "demo",
	})
	defer running.finish(Outcome{Status: Succeeded})

	// 等待异步写入协程落库。
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		stats, err := store.Stats()
		if err == nil && stats.Running == 1 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	stats, err := store.Stats()
	if err != nil {
		t.Fatalf("stats before clear: %v", err)
	}
	if stats.Bytes <= 0 || stats.Running != 1 {
		t.Fatalf("unexpected stats before clear: %+v", stats)
	}

	// 2. 清空追踪库保留运行中记录，同时磁盘日志文件仍在时不重扫旧日志。
	if err := store.ClearAll(context.Background()); err != nil {
		t.Fatalf("ClearAll: %v", err)
	}
	var traceCount int64
	if err := store.reader.Table("traces").Count(&traceCount).Error; err != nil {
		t.Fatalf("count traces: %v", err)
	}
	if traceCount != 1 {
		t.Fatalf("traces after ClearAll = %d, want 1 running trace", traceCount)
	}

	// 3. 清空磁盘日志文件后同步清空追踪库日志索引。
	logStatsBefore, err := out.FileStats()
	if err != nil || logStatsBefore.Bytes == 0 || logStatsBefore.Files == 0 {
		t.Fatalf("expected non-empty log files before clear, got %+v err=%v", logStatsBefore, err)
	}
	freed, err := out.ClearFiles()
	if err != nil {
		t.Fatalf("ClearFiles: %v", err)
	}
	if freed == 0 {
		t.Fatalf("expected freed bytes > 0")
	}
	if err := store.ClearLogs(context.Background()); err != nil {
		t.Fatalf("ClearLogs: %v", err)
	}
	var fileIndexCount int64
	if err := store.reader.Table("log_files").Count(&fileIndexCount).Error; err != nil {
		t.Fatalf("count log_files: %v", err)
	}
	if fileIndexCount != 0 {
		t.Fatalf("log_files after ClearLogs = %d, want 0", fileIndexCount)
	}
	matches, _ := filepath.Glob(filepath.Join(dir, "alonabot-*.log"))
	if len(matches) != 1 {
		t.Fatalf("expected 1 fresh empty log file, got %v", matches)
	}
}
