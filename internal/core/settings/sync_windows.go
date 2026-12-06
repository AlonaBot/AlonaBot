//go:build windows

package settings

// syncDirectory 在 Windows 的 Rename 已提交后直接返回，跳过目录句柄同步。
func syncDirectory(string) error { return nil }
