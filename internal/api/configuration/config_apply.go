package configuration

import (
	"errors"
	"net/http"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/api/internal/response"
	"github.com/AlonaBot/AlonaBot/internal/core/config/apply"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"github.com/AlonaBot/AlonaBot/internal/shared/httpapi"
)

// configApplyRoutes 注册应用配置与查询配置操作结果的管理入口。
func (s *HTTPHandler) configApplyRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST "+httpapi.Prefix+"/plugins/{id}/config/apply", func(w http.ResponseWriter, r *http.Request) {
		var request apply.Request
		if err := response.Decode(r, &request); err != nil {
			response.Respond(w, nil, err)
			return
		}
		if request.OperationID == "" || request.BaseGeneration == "" || request.BaseRevision == 0 {
			response.Respond(w, nil, problem.Invalid("operation_id, base_generation and base_revision are required"))
			return
		}

		result, err := s.Config.ApplyPending(r.Context(), r.PathValue("id"), request)
		response.Respond(w, result, err)
	})

	mux.HandleFunc("GET "+httpapi.Prefix+"/plugins/{id}/config/operations/{operation}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		unlock := s.Locks.Lock(id)
		defer unlock()
		operation, err := s.Store.Component.ConfigOperation(r.Context(), id, r.PathValue("operation"))
		if errors.Is(err, database.ErrNotFound) {
			response.Respond(w, nil, &validate.Error{Code: pb.ErrorCode_ERROR_CODE_NOT_FOUND, Message: "config operation not found"})
			return
		}
		if err == nil {
			operation, err = s.Config.Reconcile(r.Context(), operation)
		}
		if err != nil {
			response.Respond(w, nil, err)
			return
		}

		result, err := s.Config.ReadResult(r.Context(), operation)
		response.Respond(w, result, err)
	})
}
