package tools

import (
	"github.com/AlonaBot/AlonaBot/internal/core/tool"
	"github.com/AlonaBot/AlonaBot/internal/core/tool/policies"
)

// Handler 从已发布的工具目录读取策略，将修改交给同一批量写入入口。
type Handler struct {
	Tools    *tool.Catalog
	Policies *policies.Editor
}
