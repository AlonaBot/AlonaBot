package profiles

import (
	"encoding/json"
	"sync"

	"github.com/AlonaBot/AlonaBot/internal/core/adminauth"
	"github.com/AlonaBot/AlonaBot/internal/core/policy"
	"github.com/AlonaBot/AlonaBot/internal/core/profile/edit"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/core/tool/policies"
	"github.com/AlonaBot/AlonaBot/internal/shared/concurrent"
)

type projection interface {
	CodeConfig(id string) json.RawMessage
}

// Handler 按配置文件处理覆盖规则和绑定，工具策略与全局入口共用写入逻辑。
type Handler struct {
	AdminGrants    *adminauth.PageGrants
	CatalogLock    *sync.Mutex
	InstanceLock   *sync.Mutex
	Locks          *concurrent.KeyedLock[string]
	Policy         *policy.Policy
	ProfilesEditor *edit.Editor
	Projection     projection
	Router         *router.Router
	Settings       *settings.File
	Store          *state.Store
	ToolPolicies   *policies.Editor
}
