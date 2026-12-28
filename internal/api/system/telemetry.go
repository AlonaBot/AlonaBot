package system

import (
	"net/http"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/api/internal/response"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/telemetry"
)

// TelemetryReport 校验观测窗口后返回 Core 遥测快照，未启用时返回未找到。
func (s *Handler) TelemetryReport(w http.ResponseWriter, r *http.Request) {
	if s.Telemetry == nil {
		response.Respond(w, nil, &validate.Error{Code: pb.ErrorCode_ERROR_CODE_NOT_FOUND, Message: "core telemetry is not enabled"})
		return
	}
	query := r.URL.Query()
	window, err := telemetry.ParseWindow(query.Get("window"))
	if err != nil {
		response.Respond(w, nil, problem.Invalid(err.Error()))
		return
	}
	var since time.Time
	if query.Has("since") {
		since, err = time.Parse(time.RFC3339, query.Get("since"))
		if err != nil {
			response.Respond(w, nil, problem.Invalid("since must be RFC3339: "+err.Error()))
			return
		}
	}
	report, err := s.Telemetry.Report(r.Context(), window, since)
	response.Respond(w, report, err)
}
