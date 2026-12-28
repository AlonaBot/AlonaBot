package operators

import (
	"sync"

	"github.com/AlonaBot/AlonaBot/internal/core/policy"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
)

// Roster 负责管理员名单的读取和更新。
type Roster struct {
	AdminLock *sync.Mutex
	Policy    *policy.Policy
	Settings  *settings.File
}
