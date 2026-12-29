//go:build !linux && !darwin && !windows

package plugindata

import (
	"fmt"
	"os"
	"runtime"
)

// renameAt 在缺少独占重命名实现的平台拒绝移动文件。
func renameAt(from *os.File, fromName string, to *os.File, toName string) error {
	return fmt.Errorf("atomic no-replace rename is not supported on %s", runtime.GOOS)
}
