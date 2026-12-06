//go:build unix

package main

import (
	"os"

	"golang.org/x/sys/unix"
)

// isTerminal 判断 Unix 文件描述符是否连接交互终端。
func isTerminal(file *os.File) bool {
	_, err := unix.IoctlGetWinsize(int(file.Fd()), unix.TIOCGWINSZ)
	return err == nil
}
