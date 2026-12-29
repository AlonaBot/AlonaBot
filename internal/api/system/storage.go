package system

import (
	"context"
	"net/http"

	"github.com/AlonaBot/AlonaBot/internal/api/internal/response"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/storage"
	"github.com/AlonaBot/AlonaBot/internal/shared/httpapi"
)

// Storage 提供 Core 存储桶的通用占用查询与按标识在线清理能力。
type Storage interface {
	List(ctx context.Context) (storage.ListResult, error)
	Clear(ctx context.Context, id string) (storage.ClearResult, error)
}

// RegisterStorage 注册通用存储桶列表与清理路由。
func (s *Handler) RegisterStorage(mux *http.ServeMux) {
	mux.HandleFunc("GET "+httpapi.Prefix+"/core/storage", s.handleCoreStorageList)
	mux.HandleFunc("DELETE "+httpapi.Prefix+"/core/storage/{id}", s.handleCoreStorageDelete)
}

// handleCoreStorageList 返回 Core 已登记存储桶的实时磁盘占用列表。
func (s *Handler) handleCoreStorageList(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if s.Storage == nil {
		response.Respond(w, nil, problem.Precondition("Core storage service is not configured"))
		return
	}
	result, err := s.Storage.List(r.Context())
	response.Respond(w, result, err)
}

// handleCoreStorageDelete 按路径标识在线安全清理对应存储桶。
func (s *Handler) handleCoreStorageDelete(w http.ResponseWriter, r *http.Request) {
	if s.Storage == nil {
		response.Respond(w, nil, problem.Precondition("Core storage service is not configured"))
		return
	}
	id := r.PathValue("id")
	if id == "" {
		response.Respond(w, nil, problem.Invalid("storage bucket id is required"))
		return
	}
	result, err := s.Storage.Clear(r.Context(), id)
	response.Respond(w, result, err)
}
