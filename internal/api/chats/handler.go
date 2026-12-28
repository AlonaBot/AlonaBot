package chats

import (
	"github.com/AlonaBot/AlonaBot/internal/core/component/catalog"
	"github.com/AlonaBot/AlonaBot/internal/core/options"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
)

// Handler 按聊天目标查询或删除会话和延续记录。
type Handler struct {
	Catalog *catalog.Reader
	Options *options.Service
	Router  *router.Router
	Store   *state.Store
}
