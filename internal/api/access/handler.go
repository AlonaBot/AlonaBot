package access

import (
	"github.com/AlonaBot/AlonaBot/internal/core/component/catalog"
	"github.com/AlonaBot/AlonaBot/internal/core/policy"
	"github.com/AlonaBot/AlonaBot/internal/core/policy/operators"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/shared/concurrent"
)

// Handler 校验权限覆盖的作用域，维护实例许可、管理员名单与全局拒绝名单。
type Handler struct {
	Admins         *operators.Roster
	Catalog        *catalog.Reader
	Commands       *policy.CommandBatch
	InstanceAccess *policy.InstanceAccessEditor
	Locks          *concurrent.KeyedLock[string]
	Policy         *policy.Policy
	Router         *router.Router
}
