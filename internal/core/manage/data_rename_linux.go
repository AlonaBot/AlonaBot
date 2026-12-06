package manage

import (
	"os"

	"golang.org/x/sys/unix"
)

// dataRenameAt 在 Linux 上相对目录句柄原子重命名，目标已存在时返回错误。
func dataRenameAt(from *os.File, fromName string, to *os.File, toName string) error {
	return unix.Renameat2(int(from.Fd()), fromName, int(to.Fd()), toName, unix.RENAME_NOREPLACE)
}
