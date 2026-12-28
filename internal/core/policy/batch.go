package policy

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/component/catalog"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/shared/concurrent"
)

// CommandBatch 将跨组件的命令策略提交与安装、卸载互斥。
type CommandBatch struct {
	Catalog     *catalog.Reader
	CatalogLock *sync.Mutex
	Locks       *concurrent.KeyedLock[string]
	Policy      *Policy
}

// Apply 依次检查组件和对应覆盖项。read 在锁内按原下标调用，只做本地转换。
// 所有项通过后一次提交，成功时由 Policy 统一通知订阅者。
func (s *CommandBatch) Apply(ctx context.Context, ids []string, read func(int) (ScopedOverride, error)) error {
	// 1. 先持目录锁，再按组件 ID 去重加锁，保留原始请求顺序。
	s.CatalogLock.Lock()
	defer s.CatalogLock.Unlock()
	ordered := slices.Clone(ids)
	slices.Sort(ordered)
	for _, id := range slices.Compact(ordered) {
		unlock := s.Locks.Lock(id)
		defer unlock()
	}

	// 2. 按请求顺序核对组件，错误指向调用方提交的下标。
	updates := make([]PluginOverride, 0, len(ids))
	for index, id := range ids {
		if _, err := s.Catalog.Installed(ctx, id); err != nil {
			var detail *validate.Error
			errors.As(problem.Failure(err), &detail)
			code := detail.Code
			if code == pb.ErrorCode_ERROR_CODE_NOT_FOUND || code == pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION {
				code = pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT
			}
			return &validate.Error{Code: code, Message: fmt.Sprintf("items[%d]: %s", index, detail.Message)}
		}
		item, err := read(index)
		if err != nil {
			return problem.Invalid(fmt.Sprintf("items[%d]: %s", index, err.Error()))
		}
		updates = append(updates, PluginOverride{PluginID: id, Scope: item.Scope, Override: item.Override})
	}
	return s.Policy.SetOverrides(ctx, updates)
}
