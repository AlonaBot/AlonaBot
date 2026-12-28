//go:build windows

package selfupdate

import (
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
)

// replaceCoreExecutable 拒绝 Windows 自更新，保留原启动路径与二进制。
// shortcut: Windows 自更新尚无中断恢复流程，具备独立恢复助手后重新开放。
func replaceCoreExecutable(_, _ string) error {
	return problem.Precondition(WindowsUnavailable)
}
