package manage

import (
	"net/http"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/adminapi"
)

// coreInfo 返回 Core 版本、Admin API 主版本、实际监听地址与启动时间。
func (s *Service) coreInfo(w http.ResponseWriter, r *http.Request) {
	version, listen, startedAt := s.opt.CoreInfo()
	var startedText string
	if !startedAt.IsZero() {
		startedText = startedAt.UTC().Format(time.RFC3339)
	}
	respond(w, struct {
		Version       string `json:"version"`
		Listen        string `json:"listen"`
		AdminAPIMajor uint32 `json:"admin_api_major"`
		StartedAt     string `json:"started_at,omitempty"`
	}{version, listen, adminapi.Major, startedText}, nil)
}
