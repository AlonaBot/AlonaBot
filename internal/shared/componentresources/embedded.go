package componentresources

import (
	"embed"
	"io/fs"
)

// WithEmbeddedFiles 供 CLI 生成的库应用绑定调用。每个入口只看到自己的页面和随包文件。
func (r Resources) WithEmbeddedFiles(files embed.FS, dir string, pages bool, executable []string) Resources {
	root, err := fs.Sub(files, dir)
	if err != nil {
		r.Err = err
		return r
	}
	if pages {
		r.PageRoot = EmbeddedRoot{root, executable}
	}
	r.Assets, r.Err = Subdirectory(root, AssetsDirectory)
	return r
}

// EmbeddedRoot 补回 embed.FS 未保存的执行位。
type EmbeddedRoot struct {
	fs.FS
	Executable []string
}
