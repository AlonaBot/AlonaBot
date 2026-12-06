//go:build unix

package main

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// prepareCore 保留 Unix Core 进程跟踪使用的默认进程属性。
func prepareCore(*exec.Cmd) {}

// interruptCore 发送 Unix Core 停机验证使用的中断信号。
func interruptCore(process *os.Process) error { return process.Signal(os.Interrupt) }

// processExists 通过系统调用探测对应 PID 是否仍存在。
func processExists(pid int) (bool, error) {
	err := syscall.Kill(pid, 0)
	if errors.Is(err, syscall.ESRCH) {
		return false, nil
	}
	if errors.Is(err, syscall.EPERM) {
		return true, nil
	}
	return err == nil, err
}

// processGroup 用负 PID 标识需要探测的进程组。
func processGroup(pid int) []int { return []int{-pid} }

// lockHeld 探测数据目录的 Core 实例锁是否仍被持有。
func lockHeld(path string) (held bool, err error) {
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return false, err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	for {
		err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if !errors.Is(err, syscall.EINTR) {
			break
		}
	}
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return false, syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
}

// killedState 校验 Unix 进程是否以预期的强制终止状态结束。
func killedState(state *os.ProcessState) bool {
	status := state.Sys().(syscall.WaitStatus)
	return status.Signaled() && status.Signal() == syscall.SIGKILL
}

// addressInUse 识别 Unix 监听地址占用错误。
func addressInUse(err error) bool { return errors.Is(err, syscall.EADDRINUSE) }
