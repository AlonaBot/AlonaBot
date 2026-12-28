package changelog

import (
	"github.com/AlonaBot/AlonaBot/internal/core/component/catalog"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/shared/concurrent"
)

// Handler 按请求语言读取 Core 和已安装组件的发行记录。
type Handler struct {
	Catalog *catalog.Reader
	Locks   *concurrent.KeyedLock[string]
	Store   *state.Store
}
