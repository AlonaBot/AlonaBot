package system

import (
	"context"
	"net/http"

	"github.com/AlonaBot/AlonaBot/internal/api/internal/response"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/shared/httpapi"
)

// Core 可清理的存储目标标识。
const (
	StorageTargetLogs       = "logs"
	StorageTargetTraceDB    = "trace_db"
	StorageTargetBuildCache = "build_cache"
)

// StorageLogs 描述磁盘轮转日志文件的当前占用。
type StorageLogs struct {
	Bytes int64 `json:"bytes"`
	Files int   `json:"files"`
}

// StorageTraceDB 描述调用追踪与执行记录数据库的当前占用与状态。
type StorageTraceDB struct {
	Bytes   int64 `json:"bytes"`
	Enabled bool  `json:"enabled"`
	Running int   `json:"running"`
}

// StorageBuildCache 描述源码构建缓存与暂存目录的当前占用。
type StorageBuildCache struct {
	Bytes int64 `json:"bytes"`
	Busy  bool  `json:"busy"`
}

// StorageSummary 汇总系统设置中展示的三类可清理存储占用。
type StorageSummary struct {
	Logs       StorageLogs       `json:"logs"`
	TraceDB    StorageTraceDB    `json:"trace_db"`
	BuildCache StorageBuildCache `json:"build_cache"`
}

// StorageClearResult 返回一次存储清理释放的字节数和最新占用快照。
type StorageClearResult struct {
	Target     string         `json:"target"`
	FreedBytes int64          `json:"freed_bytes"`
	Storage    StorageSummary `json:"storage"`
}

// Storage 提供日志、追踪库与构建缓存的磁盘占用查询与在线安全清理。
type Storage interface {
	Inspect(ctx context.Context) (StorageSummary, error)
	Clear(ctx context.Context, target string) (StorageClearResult, error)
}

// RegisterStorage 注册系统存储占用查询与清理路由。
func (s *Handler) RegisterStorage(mux *http.ServeMux) {
	mux.HandleFunc("GET "+httpapi.Prefix+"/core/storage", s.handleCoreStorage)
	mux.HandleFunc("POST "+httpapi.Prefix+"/core/storage/clear", s.handleCoreStorageClear)
}

// handleCoreStorage 返回当前日志、追踪库和构建缓存的磁盘占用。
func (s *Handler) handleCoreStorage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if s.Storage == nil {
		response.Respond(w, nil, problem.Precondition("Core storage service is not configured"))
		return
	}
	summary, err := s.Storage.Inspect(r.Context())
	response.Respond(w, summary, err)
}

// handleCoreStorageClear 校验目标并在线清理指定类型的日志、追踪库或构建缓存。
func (s *Handler) handleCoreStorageClear(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Target string `json:"target"`
	}
	if err := response.Decode(r, &request); err != nil {
		response.Respond(w, nil, err)
		return
	}
	switch request.Target {
	case StorageTargetLogs, StorageTargetTraceDB, StorageTargetBuildCache:
	default:
		response.Respond(w, nil, problem.Invalid("target must be logs, trace_db, or build_cache"))
		return
	}
	if s.Storage == nil {
		response.Respond(w, nil, problem.Precondition("Core storage service is not configured"))
		return
	}
	result, err := s.Storage.Clear(r.Context(), request.Target)
	response.Respond(w, result, err)
}
