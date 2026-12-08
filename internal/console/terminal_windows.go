package console

import (
	"os"

	"golang.org/x/sys/windows"
)

// IsTerminal 判断 Windows 文件句柄是否连接交互终端。
func IsTerminal(file *os.File) bool {
	var mode uint32
	return windows.GetConsoleMode(windows.Handle(file.Fd()), &mode) == nil
}
