package build

import (
	"github.com/AlonaBot/AlonaBot/internal/core/build"
)

// Handler 查询工具链版本并受理缓存清理请求。
type Handler struct {
	Builder *build.Builder
}
