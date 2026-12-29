// Package storage 提供 Core 各存储桶的通用磁盘占用查询与在线安全清理服务。
package storage

import (
	"context"
	"fmt"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
)

// Core 预置的存储桶标识。
const (
	BucketLogs       = "logs"
	BucketTraceDB    = "trace_db"
	BucketBuildCache = "build_cache"
)

// Item 描述单个 Core 存储桶的实时占用与可清理状态。
type Item struct {
	ID         string         `json:"id"`
	Bytes      int64          `json:"bytes"`
	ItemCount  *int           `json:"item_count,omitempty"`
	Clearable  bool           `json:"clearable"` // 由服务按是否登记清理回调填写。
	Busy       bool           `json:"busy,omitempty"`
	Attributes map[string]any `json:"attributes,omitempty"`
}

// ListResult 返回全部已登记存储桶的实时占用列表。
type ListResult struct {
	Items []Item `json:"items"`
}

// ClearResult 返回单次清理指定存储桶释放的字节数。
type ClearResult struct {
	ID         string `json:"id"`
	FreedBytes int64  `json:"freed_bytes"`
}

// Bucket 定义单个存储桶的占用查询与在线清理回调。
type Bucket struct {
	ID      string
	Inspect func(ctx context.Context) (Item, error)
	Clear   func(ctx context.Context) (int64, error)
}

// Service 按登记顺序聚合 Core 各存储桶，提供统一的列表查询与按 ID 清理入口。
type Service struct {
	order []string
	byID  map[string]Bucket
}

// New 忽略空标识。重复登记时保留首次登记的位置，查询与清理均使用最后一次登记的回调。
func New(buckets ...Bucket) *Service {
	svc := &Service{
		order: make([]string, 0, len(buckets)),
		byID:  make(map[string]Bucket, len(buckets)),
	}
	for _, b := range buckets {
		if b.ID == "" {
			continue
		}
		if _, exists := svc.byID[b.ID]; !exists {
			svc.order = append(svc.order, b.ID)
		}
		svc.byID[b.ID] = b
	}
	return svc
}

// List 按登记顺序查询全部存储桶的当前磁盘占用。
func (s *Service) List(ctx context.Context) (ListResult, error) {
	items := make([]Item, 0, len(s.order))
	for _, id := range s.order {
		b := s.byID[id]
		if b.Inspect == nil {
			continue
		}
		item, err := b.Inspect(ctx)
		if err != nil {
			return ListResult{}, fmt.Errorf("inspect storage bucket %s: %w", b.ID, err)
		}
		item.ID = b.ID
		item.Clearable = b.Clear != nil
		items = append(items, item)
	}
	return ListResult{Items: items}, nil
}

// Clear 清理指定存储桶，部分失败时同时返回已释放的字节数和错误。
func (s *Service) Clear(ctx context.Context, id string) (ClearResult, error) {
	b, ok := s.byID[id]
	if !ok {
		return ClearResult{}, &validate.Error{
			Code:    pb.ErrorCode_ERROR_CODE_NOT_FOUND,
			Message: "storage bucket not found: " + id,
		}
	}
	if b.Clear == nil {
		return ClearResult{}, problem.Precondition("storage bucket is not clearable: " + id)
	}
	if err := ctx.Err(); err != nil {
		return ClearResult{}, err
	}
	freed, err := b.Clear(ctx)
	return ClearResult{ID: id, FreedBytes: freed}, err
}
