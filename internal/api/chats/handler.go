package chats

import (
	corechat "github.com/AlonaBot/AlonaBot/internal/core/chat"
)

// Handler 按聊天目标查询或删除会话和延续记录。
type Handler struct {
	Service *corechat.Service
}
