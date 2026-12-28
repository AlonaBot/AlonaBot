package concurrent

import "sync"

// KeyedLock 为每个键保留同一把锁，直到所属对象释放。零值可用，首次使用后不可复制。
type KeyedLock[K comparable] struct{ locks sync.Map }

func (l *KeyedLock[K]) mutex(key K) *sync.Mutex {
	value, _ := l.locks.LoadOrStore(key, new(sync.Mutex))
	return value.(*sync.Mutex)
}

// Lock 等待取得该键的锁，调用方须调用一次返回的释放函数。
func (l *KeyedLock[K]) Lock(key K) func() {
	m := l.mutex(key)
	m.Lock()
	return m.Unlock
}

// TryLock 立即尝试加锁。成功时调用方须释放一次，失败时返回 nil 和 false。
func (l *KeyedLock[K]) TryLock(key K) (func(), bool) {
	m := l.mutex(key)
	if !m.TryLock() {
		return nil, false
	}
	return m.Unlock, true
}
