package operators

import (
	"sync"

	"github.com/AlonaBot/AlonaBot/internal/core/policy"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
)

// Roster 在管理员锁内读取和更新管理员名单与全局拒绝名单。
type Roster struct {
	AdminLock *sync.Mutex
	Policy    *policy.Policy
	Settings  *settings.File
}
