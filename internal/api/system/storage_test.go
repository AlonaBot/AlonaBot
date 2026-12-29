package system

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/AlonaBot/AlonaBot/internal/core/lifecycle"
	"github.com/AlonaBot/AlonaBot/internal/shared/httpapi"
)

type stubStorage struct {
	summary    StorageSummary
	clearErr   error
	lastTarget string
}

func (s *stubStorage) Inspect(_ context.Context) (StorageSummary, error) {
	return s.summary, nil
}

func (s *stubStorage) Clear(_ context.Context, target string) (StorageClearResult, error) {
	s.lastTarget = target
	if s.clearErr != nil {
		return StorageClearResult{}, s.clearErr
	}
	return StorageClearResult{Target: target, FreedBytes: 4096, Storage: s.summary}, nil
}

func TestStorageEndpoints(t *testing.T) {
	stub := &stubStorage{
		summary: StorageSummary{
			Logs:       StorageLogs{Bytes: 2048, Files: 2},
			TraceDB:    StorageTraceDB{Bytes: 8192, Enabled: true, Running: 1},
			BuildCache: StorageBuildCache{Bytes: 16384, Busy: false},
		},
	}
	h := &Handler{Storage: stub}
	mux := http.NewServeMux()
	h.RegisterStorage(mux)

	// 1. 查询存储占用返回三类数据。
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, httpapi.Prefix+"/core/storage", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET storage status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var got StorageSummary
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode summary: %v", err)
	}
	if got.Logs.Bytes != 2048 || got.TraceDB.Running != 1 || got.BuildCache.Bytes != 16384 {
		t.Fatalf("unexpected summary: %+v", got)
	}

	// 2. 清理非法 target 返回 400。
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, httpapi.Prefix+"/core/storage/clear", bytes.NewBufferString(`{"target":"state"}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid target status = %d, want 400", rec.Code)
	}

	// 3. 清理有效 target 返回释放字节数。
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, httpapi.Prefix+"/core/storage/clear", bytes.NewBufferString(`{"target":"trace_db"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("clear trace_db status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if stub.lastTarget != StorageTargetTraceDB {
		t.Fatalf("lastTarget = %q, want %q", stub.lastTarget, StorageTargetTraceDB)
	}

	// 4. 构建忙碌冲突透传为 409。
	gate := &lifecycle.Gate{}
	if err := gate.TryAcquireLifecycle("restart"); err != nil {
		t.Fatalf("acquire gate: %v", err)
	}
	stub.clearErr = gate.TryAcquireLifecycle("clean_build_cache")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, httpapi.Prefix+"/core/storage/clear", bytes.NewBufferString(`{"target":"build_cache"}`)))
	if rec.Code != http.StatusConflict {
		t.Fatalf("busy conflict status = %d, want 409 (body=%s)", rec.Code, rec.Body.String())
	}
}
