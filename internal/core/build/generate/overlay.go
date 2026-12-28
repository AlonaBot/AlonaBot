package generate

import (
	"os"
	"path/filepath"
)

// Overlay 保存 Go 构建视图中的绝对路径替换，空值表示删除。
type Overlay map[string]string

// ReadFile 读取虚拟路径在构建视图中对应的内容。
func (o Overlay) ReadFile(path string) ([]byte, error) {
	if replacement, exists := o[filepath.Clean(path)]; exists {
		if replacement == "" {
			return nil, &os.PathError{Op: "open", Path: path, Err: os.ErrNotExist}
		}
		path = replacement
	}
	return os.ReadFile(path)
}
