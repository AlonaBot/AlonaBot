package main

import (
	"os"

	"golang.org/x/sys/windows"
)

// isTerminal 判断 Windows 文件句柄是否连接交互终端。
func isTerminal(file *os.File) bool {
	var mode uint32
	return windows.GetConsoleMode(windows.Handle(file.Fd()), &mode) == nil
}
