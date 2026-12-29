package catalog

import (
	"context"
	"io/fs"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
)

// Records 读取安装清单与运行状态，写入由安装和生命周期操作分别负责。
type Records interface {
	Installs(context.Context) ([]component.Install, error)
	GetInstall(context.Context, string) (component.Install, error)
	Enabled(context.Context, string) (bool, error)
	Active(context.Context, string) (string, error)
	RuntimeStatus(context.Context, string) (component.RuntimeStatus, error)
	Retained(context.Context, string) ([]string, error)
	Journals(context.Context, string) ([]component.Journal, error)
	GenerationCreatedAt(context.Context, string, string) (time.Time, error)
}

// Reader 负责程序包目录、清单与安装记录的只读查询。
type Reader struct {
	Development      map[string]*manifest.Manifest
	DevelopmentPages func(string) (*manifest.Manifest, fs.FS, map[string][]byte, string)
	PackageDir       string
	Records          Records
}
