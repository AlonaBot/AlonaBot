// Package lifecycle 提供Core 生命周期操作与组件工作的互斥准入。
package lifecycle

import (
	"fmt"
	"sync"

	"github.com/AlonaBot/AlonaBot/internal/core/problem"
)

// Conflict 将并发生命周期冲突映射为不含 affected 数组的 409 Conflict 响应。
type Conflict struct{ error }

// Unwrap 保留冲突的原始前置条件错误，HTTP 层仍按冲突类型返回 409。
func (e *Conflict) Unwrap() error { return e.error }

// Gate 用单一互斥锁统一管理 Core 生命周期动作与组件管理操作的双向准入。
// 任一组件管理任务或目录变更执行期间禁止启动 Core 重启/停机/自更新，反之亦然。
type Gate struct {
	mu           sync.Mutex   // 保护动作、组件操作计数与更新快照；网络和文件操作在锁外执行。
	activeAction string       // 空串表示空闲；重启交接成功后保持占用直到进程退出。
	activeWork   int          // 可嵌套的组件管理操作计数，每个释放函数只归还一次。
	status       UpdateStatus // 最近一次更新的快照，查询方只取得副本。
}

// UpdateStatus 在锁内复制升级状态，并补齐缺省状态与当前版本。
func (c *Gate) UpdateStatus(currentVersion string) UpdateStatus {
	c.mu.Lock()
	defer c.mu.Unlock()
	status := c.status
	if status.State == "" {
		status.State = UpdateIdle
	}
	if status.CurrentVersion == "" {
		status.CurrentVersion = currentVersion
	}
	return status
}

// TryAcquireLifecycle 在无其他生命周期操作或管理工作时占用 Core 生命周期操作权。
func (c *Gate) TryAcquireLifecycle(action string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.activeAction != "" {
		return &Conflict{problem.Precondition(fmt.Sprintf("Core lifecycle operation %q is already in progress", c.activeAction))}
	}
	if c.activeWork > 0 {
		return &Conflict{problem.Precondition("component management task is currently in progress")}
	}
	c.activeAction = action
	return nil
}

// TryBeginWork 登记管理工作并返回释放函数，Core 正处理生命周期操作时拒绝登记。
func (c *Gate) TryBeginWork() (func(), error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.activeAction != "" {
		return nil, &Conflict{problem.Precondition(fmt.Sprintf("Core lifecycle operation %q is already in progress", c.activeAction))}
	}
	c.activeWork++
	var once sync.Once
	return func() {
		// 嵌套管理路径可能共用清理入口，计数只随首次释放递减。
		once.Do(func() {
			c.mu.Lock()
			c.activeWork--
			c.mu.Unlock()
		})
	}, nil
}

// Busy 报告当前是否存在进行中的生命周期操作或组件管理工作。
func (c *Gate) Busy() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.activeAction != "" || c.activeWork > 0
}

// Release 在传入操作与当前持有者一致时归还 Core 生命周期操作权。
func (c *Gate) Release(action string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.activeAction == action {
		c.activeAction = ""
	}
}

// SetUpdateStatus 在锁内替换整个 Core 升级状态。
func (c *Gate) SetUpdateStatus(status UpdateStatus) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.status = status
}

// UpdateProgress 在锁内更新已下载字节数，保留其余升级状态字段。
func (c *Gate) UpdateProgress(downloaded int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.status.DownloadedBytes = downloaded
}
