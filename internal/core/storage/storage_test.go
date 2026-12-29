package storage

import (
	"context"
	"errors"
	"testing"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
)

func TestServiceListAndClear(t *testing.T) {
	files := 3
	cleared := false
	svc := New(
		Bucket{
			ID: BucketLogs,
			Inspect: func(context.Context) (Item, error) {
				return Item{Bytes: 2048, ItemCount: &files, Clearable: true}, nil
			},
			Clear: func(context.Context) (int64, error) {
				cleared = true
				return 2048, nil
			},
		},
		Bucket{
			ID: BucketTraceDB,
			Inspect: func(context.Context) (Item, error) {
				return Item{Bytes: 0, Clearable: false, Attributes: map[string]any{"enabled": false}}, nil
			},
		},
	)

	// 1. 列表按登记顺序返回全部存储桶并自动补全 ID。
	got, err := svc.List(t.Context())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(got.Items) != 2 || got.Items[0].ID != BucketLogs || got.Items[0].Bytes != 2048 || got.Items[1].ID != BucketTraceDB {
		t.Fatalf("unexpected items: %+v", got.Items)
	}

	// 2. 清理已登记可清理的存储桶成功并返回释放字节数。
	res, err := svc.Clear(t.Context(), BucketLogs)
	if err != nil {
		t.Fatalf("Clear logs: %v", err)
	}
	if !cleared || res.ID != BucketLogs || res.FreedBytes != 2048 {
		t.Fatalf("unexpected clear result: %+v", res)
	}

	// 3. 清理未知存储桶返回 NOT_FOUND。
	_, err = svc.Clear(t.Context(), "unknown")
	var verr *validate.Error
	if !errors.As(err, &verr) || verr.Code != pb.ErrorCode_ERROR_CODE_NOT_FOUND {
		t.Fatalf("unknown bucket err = %v, want NOT_FOUND", err)
	}

	// 4. 清理未提供 Clear 回调的存储桶返回错误。
	if _, err := svc.Clear(t.Context(), BucketTraceDB); err == nil {
		t.Fatalf("expected error clearing non-clearable bucket")
	}
}
