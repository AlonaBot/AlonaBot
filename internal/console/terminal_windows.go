//go:build windows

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

// TerminalWidth 返回 Windows 控制台可见窗口列宽；查询失败或无效时返回 0。
func TerminalWidth(file *os.File) int {
	var info windows.ConsoleScreenBufferInfo
	if err := windows.GetConsoleScreenBufferInfo(windows.Handle(file.Fd()), &info); err != nil {
		return 0
	}
	width := int(info.Window.Right - info.Window.Left + 1)
	if width <= 0 {
		return 0
	}
	return width
}

// EnableVirtualTerminal 为 Windows 控制台开启虚拟终端序列处理，失败时返回 false。
func EnableVirtualTerminal(file *os.File) bool {
	handle := windows.Handle(file.Fd())
	var mode uint32
	if err := windows.GetConsoleMode(handle, &mode); err != nil {
		return false
	}
	if mode&windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING != 0 {
		return true
	}
	return windows.SetConsoleMode(handle, mode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING) == nil
}
