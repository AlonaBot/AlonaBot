package app

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"

	"github.com/AlonaBot/AlonaBot/internal/core/settings"
)

// LifecycleAction 标识管理端向 Core 主循环发出的进程级生命周期动作。
type LifecycleAction int

const (
	// LifecycleNone 表示未收到进程级重启或停机请求。
	LifecycleNone LifecycleAction = iota
	// LifecycleRestart 表示优雅停机并释放全部锁后，以原启动环境重新启动 Core。
	LifecycleRestart
	// LifecycleShutdown 表示优雅停机并退出 Core 进程。
	LifecycleShutdown
)

// RestartSpec 描述优雅停机并释放全部锁后原地接管重启所需的执行参数。
type RestartSpec struct {
	Executable string   `json:"executable"`
	Args       []string `json:"args"`     // 保留原 argv，包括 argv[0]。
	Environ    []string `json:"environ"`  // 代理环境变量改写前的进程环境。
	DataDir    string   `json:"data_dir"` // Windows 重启助手据此等待 core.lock 释放。
}

// ExecutablePath 返回启动极早期解析并锁定的 Core 可执行文件绝对路径。
func (c *Core) ExecutablePath() string { return c.executablePath }

// DevelopmentMode 报告本次 Core 是否以开发组件或开发 WebUI 模式启动。
func (c *Core) DevelopmentMode() bool { return c.developmentMode }

// CanRestart 报告当前启动入口是否接入了 RestartSpec 接管闭环且解析到可执行文件路径。
func (c *Core) CanRestart() bool { return c.restartSupported && c.executablePath != "" }

// RequestRestart 向主循环投递优雅重启信号，不经过 c.management.Wait 阻塞链。
func (c *Core) RequestRestart() error {
	if !c.CanRestart() {
		return errors.New("Core restart is not supported by the current host entry point")
	}
	return c.requestLifecycleAction(LifecycleRestart)
}

// RequestShutdown 向主循环投递优雅停机信号。
func (c *Core) RequestShutdown() error {
	return c.requestLifecycleAction(LifecycleShutdown)
}

func (c *Core) requestLifecycleAction(action LifecycleAction) error {
	c.lifecycleMu.Lock()
	defer c.lifecycleMu.Unlock()
	// 与 shutdown 关闭 stopping 共用锁，使动作接纳和停机开始只有一个先后顺序。
	select {
	case <-c.stopping:
		return errors.New("Core is already stopping")
	default:
	}
	if c.lifecycleAction != LifecycleNone {
		return errors.New("Core lifecycle action is already scheduled")
	}
	c.lifecycleAction = action
	// 只有首次接纳的动作占用容量为 1 的通道，投递无需等待主循环或管理任务排空。
	c.lifecycleSignal <- struct{}{}
	return nil
}

// RestartSpec 在 Core.Wait 返回后报告是否请求了原地重启，并返回执行接管所需的快照参数。
// 若存在延迟持锁或关闭失败，返回非 nil 错误，调用方必须放弃重启并以非 0 退出。
func (c *Core) RestartSpec() (RestartSpec, bool, error) {
	<-c.done
	c.lifecycleMu.Lock()
	action := c.lifecycleAction
	locksReleased := c.locksReleased
	c.lifecycleMu.Unlock()

	if action != LifecycleRestart {
		return RestartSpec{}, false, nil
	}
	if !locksReleased {
		return RestartSpec{}, false, errors.New("Core shutdown did not release all locks; refusing to restart")
	}
	if c.executablePath == "" {
		return RestartSpec{}, false, errors.New("Core executable path is empty; refusing to restart")
	}
	return RestartSpec{
		Executable: c.executablePath,
		Args:       slices.Clone(os.Args),
		Environ:    slices.Clone(c.initialEnviron),
		DataDir:    c.dir,
	}, true, nil
}

// resolveExecutablePath 在启动早期解析当前进程可执行文件路径并展开符号链接，
// 防止 Linux 上二进制改名后 os.Executable 跟随 inode 指向 .bak 路径。
func resolveExecutablePath() string {
	executable, err := os.Executable()
	if err != nil || executable == "" {
		return ""
	}
	if resolved, evalErr := filepath.EvalSymlinks(executable); evalErr == nil && resolved != "" {
		return resolved
	}
	if abs, absErr := filepath.Abs(executable); absErr == nil && abs != "" {
		return abs
	}
	return executable
}

// hasDevelopmentComponents 判断组件列表是否包含非内置运行期 Adapter 的开发组件。
func hasDevelopmentComponents(components []Component, runtimeAdapters map[string]settings.AdapterSettings) bool {
	for _, entry := range components {
		if entry.adapter != nil {
			object := reflect.ValueOf(entry.adapter.Owner())
			if !(object.Kind() == reflect.Pointer && object.IsNil()) {
				if _, isRuntime := runtimeAdapters[entry.adapter.AdapterID()]; isRuntime {
					continue
				}
			}
		}
		return true
	}
	return false
}
