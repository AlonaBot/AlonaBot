//go:build unix

package console

import (
	"os"

	"golang.org/x/sys/unix"
)

// IsTerminal 判断 Unix 文件描述符是否连接交互终端。
func IsTerminal(file *os.File) bool {
	_, err := unix.IoctlGetWinsize(int(file.Fd()), unix.TIOCGWINSZ)
	return err == nil
}
