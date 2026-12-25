package manage

import (
	"net/http"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/telemetry"
)

// coreTelemetry 校验观测窗口后返回 Core 遥测快照，未启用时返回未找到。
func (s *Service) coreTelemetry(w http.ResponseWriter, r *http.Request) {
	if s.opt.Telemetry == nil {
		respond(w, nil, &validate.Error{Code: pb.ErrorCode_ERROR_CODE_NOT_FOUND, Message: "core telemetry is not enabled"})
		return
	}
	query := r.URL.Query()
	window, err := telemetry.ParseWindow(query.Get("window"))
	if err != nil {
		respond(w, nil, invalid(err.Error()))
		return
	}
	var since time.Time
	if query.Has("since") {
		since, err = time.Parse(time.RFC3339, query.Get("since"))
		if err != nil {
			respond(w, nil, invalid("since must be RFC3339: "+err.Error()))
			return
		}
	}
	report, err := s.opt.Telemetry.Snapshot(r.Context(), window, since)
	respond(w, report, err)
}
