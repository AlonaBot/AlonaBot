package tracing

import (
	"io"
	"testing"

	"github.com/AlonaBot/AlonaBot/internal/core/logging"
)

// TestTraceRecoveryAfterClear 验证重启后保留清理水位和未结束调用，回放只补入清理后追加的日志。
func TestTraceRecoveryAfterClear(t *testing.T) {
	options := logging.FileOptions{
		Dir: t.TempDir(), MaxSize: logging.DefaultMaxFileSize,
		MaxTotal: logging.DefaultMaxTotalSize, MaxAgeDays: logging.DefaultMaxAgeDays,
	}
	openStore := func() *Store {
		t.Helper()
		store, err := Open(options, func() Retention {
			return Retention{Execution: 7, Body: 7, Preview: 7}
		}, func(err error) { t.Error(err) })
		if err != nil {
			t.Fatal(err)
		}
		return store
	}
	closeStore := func(store *Store) {
		t.Helper()
		if err := store.Close(); err != nil {
			t.Fatal(err)
		}
	}

	// 1. 清理前写入已结束和运行中的调用，保留日志文件。
	out, err := logging.Open(logging.Options{Format: logging.FormatJSON, Stderr: io.Discard, BufferRecords: 16})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := out.Close(); err != nil {
			t.Error(err)
		}
	}()
	if err := out.EnableFile(options); err != nil {
		t.Fatal(err)
	}
	out.Logger().Info("before")
	store := openStore()
	ctx := Recorder{Store: store}.Context(t.Context())
	_, done := start(RootContext(ctx), Step{Root: true, Category: Command, Operation: "done"})
	done.End(Outcome{Status: Succeeded})
	_, running := start(RootContext(ctx), Step{Root: true, Category: Command, Operation: "running"})
	_, err = store.ClearAll(ctx)
	closeStore(store)
	if err != nil {
		t.Fatal(err)
	}

	// 2. 在追踪库关闭期间追加日志，重启并通过封存等待回放完成。
	out.Logger().Info("after")
	closeStore(openStore())

	// 3. 核对持久化结果，旧文件的前半段和已清理的调用都应保持不可见。
	restored := openStore()
	defer closeStore(restored)
	var traces []traceRow
	if err := restored.reader.Table("traces").Find(&traces).Error; err != nil {
		t.Fatal(err)
	}
	if len(traces) != 1 || traces[0].TraceID != running.trace || traces[0].Status != Interrupted {
		t.Fatalf("recovered traces = %+v, want only the interrupted call", traces)
	}
	err = restored.Read(t.Context(), nil, func(snapshot *Snapshot) error {
		page, _, err := snapshot.LogPage(LogQuery{Page: PageRequest{Limit: 2}})
		if err == nil && (len(page.Rows) != 1 || page.Rows[0].Log.Message != "after") {
			t.Errorf("recovered logs = %+v, want only the appended record", page.Rows)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}
