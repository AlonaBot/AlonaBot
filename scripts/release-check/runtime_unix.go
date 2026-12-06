//go:build unix

package main

import (
	"fmt"
	"os"
	"os/exec"
)

// prepareRuntime 保留 Unix 验证进程的默认启动属性。
func prepareRuntime(*exec.Cmd) {}

// interruptRuntime 向 Unix 验证进程发送中断信号。
func interruptRuntime(process *os.Process) error { return process.Signal(os.Interrupt) }

// checkTokenPermissions 校验 Unix 首次管理凭据的文件权限。
func checkTokenPermissions(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if info.Mode().Perm() != fileMode {
		return fmt.Errorf("first token mode = %s; want 0600", info.Mode())
	}
	return nil
}
