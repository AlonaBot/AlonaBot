package data

import (
	"github.com/AlonaBot/AlonaBot/internal/core/plugindata"
)

// Handler 提供组件受管数据库、KV 与数据文件的 HTTP 入口。
type Handler struct {
	Service *plugindata.Service
}
