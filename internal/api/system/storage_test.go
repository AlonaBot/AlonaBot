package system

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/lifecycle"
	"github.com/AlonaBot/AlonaBot/internal/core/storage"
	"github.com/AlonaBot/AlonaBot/internal/shared/httpapi"
)

type stubStorage struct {
	items    []storage.Item
	clearErr error
	lastID   string
}

func (s *stubStorage) List(_ context.Context) (storage.ListResult, error) {
	return storage.ListResult{Items: s.items}, nil
}

func (s *stubStorage) Clear(_ context.Context, id string) (storage.ClearResult, error) {
	s.lastID = id
	if s.clearErr != nil {
		return storage.ClearResult{}, s.clearErr
	}
	for _, item := range s.items {
		if item.ID == id {
			return storage.ClearResult{ID: id, FreedBytes: 4096}, nil
		}
	}
	return storage.ClearResult{}, &validate.Error{
		Code:    pb.ErrorCode_ERROR_CODE_NOT_FOUND,
		Message: "storage bucket not found: " + id,
	}
}

func TestStorageEndpoints(t *testing.T) {
	files := 2
	stub := &stubStorage{
		items: []storage.Item{
			{ID: storage.BucketLogs, Bytes: 2048, ItemCount: &files, Clearable: true},
			{ID: storage.BucketTraceDB, Bytes: 8192, Clearable: true, Attributes: map[string]any{"enabled": true, "running": 1}},
			{ID: storage.BucketBuildCache, Bytes: 16384, Clearable: true, Busy: false},
		},
	}
	h := &Handler{Storage: stub}
	mux := http.NewServeMux()
	h.RegisterStorage(mux)

	// 1. 查询存储占用返回通用存储桶列表。
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, httpapi.Prefix+"/core/storage", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET storage status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var got storage.ListResult
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(got.Items) != 3 || got.Items[0].ID != storage.BucketLogs || got.Items[0].Bytes != 2048 || got.Items[2].Bytes != 16384 {
		t.Fatalf("unexpected items: %+v", got.Items)
	}

	// 2. 清理未知存储桶返回 404。
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, httpapi.Prefix+"/core/storage/unknown", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown bucket status = %d, want 404 (body=%s)", rec.Code, rec.Body.String())
	}

	// 3. 清理有效存储桶返回释放字节数。
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, httpapi.Prefix+"/core/storage/trace_db", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE trace_db status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if stub.lastID != storage.BucketTraceDB {
		t.Fatalf("lastID = %q, want %q", stub.lastID, storage.BucketTraceDB)
	}
	var cleared storage.ClearResult
	if err := json.Unmarshal(rec.Body.Bytes(), &cleared); err != nil {
		t.Fatalf("decode clear result: %v", err)
	}
	if cleared.ID != storage.BucketTraceDB || cleared.FreedBytes != 4096 {
		t.Fatalf("unexpected clear result: %+v", cleared)
	}

	// 4. 构建忙碌冲突透传为 409。
	gate := &lifecycle.Gate{}
	if err := gate.TryAcquireLifecycle("restart"); err != nil {
		t.Fatalf("acquire gate: %v", err)
	}
	stub.clearErr = gate.TryAcquireLifecycle("clean_build_cache")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, httpapi.Prefix+"/core/storage/build_cache", nil))
	if rec.Code != http.StatusConflict {
		t.Fatalf("busy conflict status = %d, want 409 (body=%s)", rec.Code, rec.Body.String())
	}
}
