//go:build windows

package manage

import (
	"fmt"

	"golang.org/x/sys/windows"
)

// replaceCoreExecutable 在 Windows 上通过 MoveFileEx 完成备份与替换：
// Windows 不允许覆盖正在执行的 .exe 映像，必须先将当前映像原子重命名为 .bak 再移入新文件；
// 新文件就位失败时立即回滚 .bak。备份保留供宿主机在异常时手动回滚。
func replaceCoreExecutable(executablePath, stagedBinary string) error {
	backupPath := executablePath + ".bak"
	if err := moveFileReplace(executablePath, backupPath); err != nil {
		return fmt.Errorf("backup current Core executable to %s: %w", backupPath, err)
	}
	if err := moveFileReplace(stagedBinary, executablePath); err != nil {
		if restoreErr := moveFileReplace(backupPath, executablePath); restoreErr != nil {
			return fmt.Errorf("install new Core executable failed (%w) and rollback from backup also failed (%w)", err, restoreErr)
		}
		return fmt.Errorf("install new Core executable: %w", err)
	}
	return nil
}

func moveFileReplace(sourcePath, destinationPath string) error {
	from, err := windows.UTF16PtrFromString(sourcePath)
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(destinationPath)
	if err != nil {
		return err
	}
	return windows.MoveFileEx(from, to, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH)
}
