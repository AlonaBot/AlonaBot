package changelog

import corechangelog "github.com/AlonaBot/AlonaBot/internal/core/changelog"

// Handler 按请求语言读取 Core 和已安装组件的发行记录。
type Handler struct {
	Service *corechangelog.Service
}
