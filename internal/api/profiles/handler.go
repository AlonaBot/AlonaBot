package profiles

import (
	"encoding/json"
	"sync"

	"github.com/AlonaBot/AlonaBot/internal/core/profile/edit"
	"github.com/AlonaBot/AlonaBot/internal/core/tool/policies"
	"github.com/AlonaBot/AlonaBot/internal/shared/concurrent"
)

type projection interface {
	CodeConfig(id string) json.RawMessage
}

// HTTPHandler 按配置文件处理覆盖规则和绑定，工具策略与全局入口共用写入逻辑。
type HTTPHandler struct {
	CatalogLock     *sync.Mutex
	InstanceLock    *sync.Mutex
	Locks           *concurrent.KeyedLock[string]
	ProfilesEditor  *edit.Editor
	Projection      projection
	CommandsChanged func()
	ToolPolicies    *policies.Editor
}
