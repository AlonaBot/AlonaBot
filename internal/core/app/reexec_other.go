//go:build !unix && !windows

package app

import "errors"

// Reexec 在不支持原地重启的平台上返回错误。
func Reexec(_ RestartSpec) error {
	return errors.New("Core restart is not supported on this platform")
}

// RunWindowsRestartHelper 在非 Windows 平台上不可用。
func RunWindowsRestartHelper(_ uint64, _ string) error {
	return errors.New("internal restart helper is only supported on Windows")
}
