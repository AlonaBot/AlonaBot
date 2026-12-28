// Package tasks 提供后台任务的管理入口。
package tasks

import (
	"net/http"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/api/internal/response"
	"github.com/AlonaBot/AlonaBot/internal/core/tasks"
	"github.com/AlonaBot/AlonaBot/internal/shared/adminapi"
)

// taskView 暴露任务状态与操作返回的结果；失败时也保留已完成的部分结果。
// HTTPStatus 与 Error 沿用同步端点的错误分类，包括需要确认时的 409 与 {"affected":[…]}。
type taskView struct {
	ID         string     `json:"id"`
	Action     string     `json:"action"`
	Status     string     `json:"status"`
	CreatedAt  time.Time  `json:"created_at"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	Log        *string    `json:"log,omitempty"`
	Result     any        `json:"result,omitempty"`
	HTTPStatus int        `json:"http_status,omitempty"`
	Error      any        `json:"error,omitempty"`
}

// taskResponse 在协议边界转换业务错误和部分结果。
func taskResponse(v tasks.Result) taskView {
	out := taskView{ID: v.ID, Action: v.Action, CreatedAt: v.CreatedAt, FinishedAt: v.FinishedAt, Status: v.Status, Log: v.Log, Result: v.Value}
	if v.Err != nil {
		out.HTTPStatus, out.Error = response.ErrorResponse(v.Err)
	}
	return out
}

// Register 注册后台任务列表、带日志的详情，以及取消或删除入口。
func (s *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET "+adminapi.Prefix+"/tasks", func(w http.ResponseWriter, r *http.Request) {
		tasks := make([]taskView, 0)
		for _, v := range s.Tasks.List() {
			tasks = append(tasks, taskResponse(v))
		}
		w.Header().Set("Cache-Control", "no-store")
		response.Respond(w, struct {
			Tasks []taskView `json:"tasks"`
		}{tasks}, nil)
	})

	mux.HandleFunc("GET "+adminapi.Prefix+"/tasks/{id}", func(w http.ResponseWriter, r *http.Request) {
		value, found := s.Tasks.Detail(r.PathValue("id"))
		if !found {
			response.Respond(w, nil, &validate.Error{Code: pb.ErrorCode_ERROR_CODE_NOT_FOUND, Message: "task not found"})
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		response.Respond(w, taskResponse(value), nil)
	})

	// DELETE 取消运行中的任务，或移除已结束的任务记录。
	mux.HandleFunc("DELETE "+adminapi.Prefix+"/tasks/{id}", func(w http.ResponseWriter, r *http.Request) {
		found := s.Tasks.CancelOrRemove(r.PathValue("id"))
		if !found {
			response.Respond(w, nil, &validate.Error{Code: pb.ErrorCode_ERROR_CODE_NOT_FOUND, Message: "task not found"})
			return
		}

		response.Respond(w, struct{}{}, nil)
	})
}
