//go:build unix

package database

import (
	"errors"
	"fmt"
	"os"
)

// protectStateDirectory 在 Unix 直接返回；目录创建时已指定访问权限。
func protectStateDirectory(string) error { return nil }

// CheckFilePermissions 核对数据库及已存在的 WAL、SHM 权限为 0600。
func CheckFilePermissions(path string) error {
	for _, file := range []string{path, path + "-wal", path + "-shm"} {
		info, err := os.Stat(file)
		if errors.Is(err, os.ErrNotExist) && file != path {
			continue
		}
		if err != nil {
			return fmt.Errorf("inspect state file %q: %w", file, err)
		}
		if info.Mode().Perm() != 0o600 {
			return fmt.Errorf("state file %q has mode %04o, want 0600", file, info.Mode().Perm())
		}
	}
	return nil
}
