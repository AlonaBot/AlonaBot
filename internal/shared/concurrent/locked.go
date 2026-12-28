// Package concurrent 提供按状态和业务键隔离的互斥操作。
package concurrent

import "sync"

// Locked 保护一组共同变化的状态。零值可用，首次使用后按指针共享。
type Locked[T any] struct {
	mu    sync.Mutex
	value T
}

// Update 在锁内修改状态。回调不得保留指针或重入同一个 Locked。
func (l *Locked[T]) Update(change func(*T)) {
	l.mu.Lock()
	defer l.mu.Unlock()
	change(&l.value)
}

// Read 在锁内提取结果。回调只读访问状态，返回后仍会变化的数据需先复制。
func Read[T, R any](l *Locked[T], read func(*T) R) R {
	l.mu.Lock()
	defer l.mu.Unlock()
	return read(&l.value)
}
