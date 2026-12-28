package configuration

import (
	"encoding/json"
	"sync"

	"github.com/AlonaBot/AlonaBot/internal/core/component/catalog"
	adapterconfig "github.com/AlonaBot/AlonaBot/internal/core/component/instances"
	"github.com/AlonaBot/AlonaBot/internal/core/config/apply"
	"github.com/AlonaBot/AlonaBot/internal/core/options"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/shared/concurrent"
)

type projection interface {
	CodeConfig(id string) json.RawMessage
}

// HTTPHandler 处理配置草稿、发布结果、秘密查看与动态选项。
type HTTPHandler struct {
	Catalog        *catalog.Reader
	Config         *apply.Editor
	InstanceEditor *adapterconfig.Editor
	InstanceLock   *sync.Mutex
	Locks          *concurrent.KeyedLock[string]
	Options        *options.Service
	Projection     projection
	Settings       *settings.File
	Store          *state.Store
}
