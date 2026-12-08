package component_test

import (
	"sync"
	"sync/atomic"
	"testing"
)

// TestLockPluginSerializesSamePlugin 验证管理锁对同一插件互斥，并允许不同插件独立获取。
func TestLockPluginSerializesSamePlugin(t *testing.T) {
	s := mustOpen(t, t.TempDir())
	var inside, maxInside atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			unlock := s.LockPlugin("demo")
			defer unlock()
			n := inside.Add(1)
			for {
				m := maxInside.Load()
				if n <= m || maxInside.CompareAndSwap(m, n) {
					break
				}
			}
			inside.Add(-1)
		}()
	}
	wg.Wait()
	if maxInside.Load() != 1 {
		t.Fatalf("concurrency of management operations for one plugin = %d, want 1", maxInside.Load())
	}
	// 不同插件互不阻塞：持有 a 的同时可以取得 b。
	ua := s.LockPlugin("a")
	ub := s.LockPlugin("b")
	ub()
	ua()
}
