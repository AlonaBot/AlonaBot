package system

import (
	"net/http"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/api/internal/response"
	"github.com/AlonaBot/AlonaBot/internal/core/packages"
)

// Info 返回 Core 版本、Admin API 主版本、实际监听地址与启动时间。
func (s *Handler) Info(w http.ResponseWriter, r *http.Request) {
	version, listen, startedAt := s.CoreInfo()
	var startedText string
	if !startedAt.IsZero() {
		startedText = startedAt.UTC().Format(time.RFC3339)
	}
	response.Respond(w, struct {
		Version       string `json:"version"`
		Listen        string `json:"listen"`
		AdminAPIMajor uint32 `json:"admin_api_major"`
		StartedAt     string `json:"started_at,omitempty"`
	}{version, listen, packages.AdminAPIMajor, startedText}, nil)
}
