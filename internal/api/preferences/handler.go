package preferences

import (
	"net/http"
	"sync"

	"github.com/AlonaBot/AlonaBot/internal/core/github"
	"github.com/AlonaBot/AlonaBot/internal/core/policy"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
)

// Handler 读取和更新全局设置与下载策略。
type Handler struct {
	AdminLock  *sync.Mutex
	GitHub     *github.Client
	HTTPClient *http.Client
	Policy     *policy.Policy
	Settings   *settings.File
	Store      *state.Store
}
