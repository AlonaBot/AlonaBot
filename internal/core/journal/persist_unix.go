//go:build unix

package journal

import (
	"errors"
	"os"
)

// syncDirectory 刷新候选资源所在目录的目录项，并关闭目录句柄。
func syncDirectory(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}
