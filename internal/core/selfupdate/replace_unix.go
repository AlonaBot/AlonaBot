//go:build !windows

package selfupdate

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// replaceCoreExecutable 先在同目录写出独立备份 <executablePath>.bak（不触碰原启动路径），
// 再通过单次 POSIX os.Rename 原子替换可执行文件，全程不存在可执行路径缺失窗口。
// 备份保留供宿主机在异常时手动回滚。
func replaceCoreExecutable(executablePath, stagedBinary string) error {
	backupPath := executablePath + coreUpdateBackupSuffix
	if err := writeExecutableBackup(executablePath, backupPath); err != nil {
		return fmt.Errorf("backup current Core executable to %s: %w", backupPath, err)
	}
	if err := os.Rename(stagedBinary, executablePath); err != nil {
		return fmt.Errorf("install new Core executable: %w", err)
	}
	return nil
}

// writeExecutableBackup 将现行可执行文件复制到同目录临时文件、同步落盘并原子重命名为 backupPath。
func writeExecutableBackup(sourcePath, backupPath string) (err error) {
	// 1. 打开原文件并登记暂存备份的清理，发布前始终由本函数持有所有权。
	source, err := os.Open(sourcePath)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, source.Close()) }()

	info, err := source.Stat()
	if err != nil {
		return err
	}
	tempFile, err := os.CreateTemp(filepath.Dir(backupPath), ".alonabot-update-bak-*")
	if err != nil {
		return err
	}
	tempPath := tempFile.Name()
	committed := false
	defer func() {
		if !committed {
			if removeErr := os.Remove(tempPath); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
				err = errors.Join(err, removeErr)
			}
		}
	}()

	// 2. 复制内容与权限并同步落盘，完成后再关闭暂存文件。
	if _, copyErr := io.Copy(tempFile, source); copyErr != nil {
		return errors.Join(copyErr, tempFile.Close())
	}
	if mode := info.Mode().Perm(); mode != 0 {
		if chmodErr := tempFile.Chmod(mode); chmodErr != nil {
			return errors.Join(chmodErr, tempFile.Close())
		}
	}
	if syncErr := tempFile.Sync(); syncErr != nil {
		return errors.Join(syncErr, tempFile.Close())
	}
	if closeErr := tempFile.Close(); closeErr != nil {
		return closeErr
	}

	// 3. 原子发布备份，归还临时文件的清理所有权。
	if err := os.Rename(tempPath, backupPath); err != nil {
		return err
	}
	committed = true
	return nil
}
