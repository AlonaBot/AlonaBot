package plugindata

import (
	"os"

	"golang.org/x/sys/unix"
)

// renameAt 在 Linux 上相对目录句柄原子重命名，目标已存在时返回错误。
func renameAt(from *os.File, fromName string, to *os.File, toName string) error {
	return unix.Renameat2(int(from.Fd()), fromName, int(to.Fd()), toName, unix.RENAME_NOREPLACE)
}
