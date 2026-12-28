package access

import (
	"sync"

	"github.com/AlonaBot/AlonaBot/internal/core/component/catalog"
	"github.com/AlonaBot/AlonaBot/internal/core/policy"
	"github.com/AlonaBot/AlonaBot/internal/core/policy/operators"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/shared/concurrent"
)

// Handler 校验权限覆盖的作用域，维护实例许可和管理员名单。
type Handler struct {
	Admins      *operators.Roster
	Catalog     *catalog.Reader
	CatalogLock *sync.Mutex
	Locks       *concurrent.KeyedLock[string]
	Policy      *policy.Policy
	Router      *router.Router
	Store       *state.Store
}
