// Package catalog 提供程序包目录、清单与安装记录的只读查询。
package catalog

import (
	"errors"
	"os"
	"path/filepath"
)

// InstalledTranslations 读取安装包的语言文件，缺少翻译目录时沿用源文案。
func InstalledTranslations(directory string) (map[string][]byte, error) {
	files := make(map[string][]byte)
	entries, err := os.ReadDir(filepath.Join(directory, "i18n"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		content, err := os.ReadFile(filepath.Join(directory, "i18n", entry.Name()))
		if err != nil {
			return nil, err
		}
		files[entry.Name()] = content
	}
	return files, nil
}
