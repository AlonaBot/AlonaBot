package componentresources

import (
	"embed"
	"fmt"
	"io/fs"
	"sync"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
)

// StandaloneBuild 标识由 CLI 生成固定入口、随包文件外置的独立组件。
const StandaloneBuild = standaloneEntry != ""

// embeddedPlugins 按入口包保存只读资源的延迟加载函数。独立组件只记录包名以检查重复声明。
var embeddedPlugins sync.Map

// HasEmbeddedPlugin 仅检查入口包是否声明了静态资源，供测试宿主决定是否扫描工程。
func HasEmbeddedPlugin(entry string) bool {
	_, ok := embeddedPlugins.Load(entry)
	return ok
}

// EmbedPlugin 只接收编译进插件包的文件，重复声明保留首次绑定。
func EmbedPlugin(entry string, files embed.FS) error {
	var load func() (Binding, error)
	if !StandaloneBuild {
		load = sync.OnceValues(func() (Binding, error) {
			metadata, private := MetadataFromFS(files)
			return WithPrivateMetadata(private, metadata).ordinaryBinding(entry, manifest.RolePlugin, "")
		})
	}
	if _, loaded := embeddedPlugins.LoadOrStore(entry, load); loaded {
		return fmt.Errorf("duplicate component resource entry %q", entry)
	}
	return nil
}

// WithEmbeddedFiles 供 CLI 生成的库应用绑定调用。每个入口只看到自己的页面和随包文件。
func (r Resources) WithEmbeddedFiles(files embed.FS, dir string, pages bool) Resources {
	root, err := fs.Sub(files, dir)
	if err != nil {
		r.Err = err
		return r
	}
	if pages {
		r.PageRoot = root
	}
	r.Assets, r.Err = Subdirectory(root, AssetsDirectory)
	return r
}
