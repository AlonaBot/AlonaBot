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

// TerminalWidth 返回 Unix 终端的列宽；查询失败或无效时返回 0。
func TerminalWidth(file *os.File) int {
	ws, err := unix.IoctlGetWinsize(int(file.Fd()), unix.TIOCGWINSZ)
	if err != nil || ws.Col == 0 {
		return 0
	}
	return int(ws.Col)
}

// EnableVirtualTerminal 报告 Unix 交互终端支持 ANSI 转义序列。
func EnableVirtualTerminal(file *os.File) bool {
	return IsTerminal(file)
}
