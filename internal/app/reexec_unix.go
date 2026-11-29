//go:build unix

package app

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

// Reexec 在全部锁与监听端口释放后，使用 syscall.Exec 原地无缝替换当前 Unix 进程。
func Reexec(spec RestartSpec) error {
	if spec.Executable == "" {
		return errors.New("restart executable path is empty")
	}
	if _, err := os.Stat(spec.Executable); err != nil {
		return fmt.Errorf("inspect restart executable %s: %w", spec.Executable, err)
	}
	args := spec.Args
	if len(args) == 0 {
		args = []string{spec.Executable}
	}
	return syscall.Exec(spec.Executable, args, spec.Environ)
}

// RunWindowsRestartHelper 在非 Windows 平台上不可用。
func RunWindowsRestartHelper(_ uint64, _ string) error {
	return errors.New("internal restart helper is only supported on Windows")
}
