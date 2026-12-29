package data

import (
	coredata "github.com/AlonaBot/AlonaBot/internal/core/data"
)

// Handler 提供组件受管数据库、KV 与数据文件的 HTTP 入口。
type Handler struct {
	Service *coredata.Service
}
