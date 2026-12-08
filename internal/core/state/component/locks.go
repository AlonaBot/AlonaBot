package component

import "sync"

// LockPlugin 串行化同一插件的管理操作（install/enable/disable/reload/update/rollback/uninstall），
// 返回解锁函数；不同插件互不阻塞，也不影响普通 Handler。
func (s *Store) LockPlugin(pluginID string) (unlock func()) {
	s.mu.Lock()
	m, ok := s.pluginM[pluginID]
	if !ok {
		m = &sync.Mutex{}
		s.pluginM[pluginID] = m
	}
	s.mu.Unlock()
	m.Lock()
	return m.Unlock
}
