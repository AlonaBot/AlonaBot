package data

import (
	"github.com/AlonaBot/AlonaBot/internal/core/component/catalog"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/shared/concurrent"
)

// Handler 在组件锁内定位指定代次的数据库和数据文件。
type Handler struct {
	Locks      *concurrent.KeyedLock[string]
	PackageDir string
	Catalog    *catalog.Reader
	Store      *state.Store
}
