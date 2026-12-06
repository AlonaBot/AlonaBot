//go:build !windows

package config

import (
	"errors"
	"os"
)

// syncDirectory 刷新目录项，并合并同步和关闭错误。
func syncDirectory(path string) error {
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
}
