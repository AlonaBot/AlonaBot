package app

import (
	"context"

	"github.com/AlonaBot/AlonaBot/internal/core/router"
)

// acquireActivity 将本次业务 Session 的活动归属交给 runtime。
func (a *assembly) acquireActivity(caller router.Caller) (func(), error) {
	return a.runtime.AcquireActivity(caller)
}

// ensureActive 经 runtime 等待可用 Session 并取得活动引用。
func (a *assembly) ensureActive(ctx context.Context, id string, bytes int64) (func(), error) {
	return a.runtime.EnsureActive(ctx, id, bytes)
}
