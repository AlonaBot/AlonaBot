package packages

import (
	"context"
	"io"
	"net/http"

	"github.com/AlonaBot/AlonaBot/internal/api/internal/response"
	"github.com/AlonaBot/AlonaBot/internal/core/auth"
	components "github.com/AlonaBot/AlonaBot/internal/core/component"
	"github.com/AlonaBot/AlonaBot/internal/core/packages"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/shared/httpapi"
)

// Register 注册程序包列表、安装与生命周期操作；源码构建通过后台任务返回结果。
func (s *HTTPHandler) Register(mux *http.ServeMux, authentication *auth.Auth) {
	const previewPath = httpapi.Prefix + "/packages/install/preview"
	install := func(w http.ResponseWriter, r *http.Request) {
		preview := r.URL.Path == previewPath
		if multipartUpload(r) {
			result, err := s.uploadPackage(r, false, preview)
			response.Respond(w, result, err)
			return
		}

		var input packages.InstallRequest
		if err := response.Decode(r, &input); err != nil {
			response.Respond(w, nil, err)
			return
		}

		request := components.Installation{InstallRequest: input, Preview: preview}
		// 源码构建作为后台任务运行，返回 202 与任务 ID，经 /api/v1/tasks/{id} 查询。
		if request.Build {
			taskID, err := s.Tasks.Start("install", func(ctx context.Context, log io.Writer) (any, error) {
				request.Output = log
				return s.Installer.Install(ctx, request)
			})
			if err != nil {
				response.Respond(w, nil, err)
				return
			}
			response.RespondTask(w, taskID)
			return
		}

		result, err := s.Installer.Install(r.Context(), request)
		response.Respond(w, result, err)
	}
	mux.HandleFunc("POST "+httpapi.Prefix+"/packages/install", install)
	mux.HandleFunc("POST "+previewPath, install)

	const actionPath = "POST " + httpapi.Prefix + "/packages/"
	mux.HandleFunc(actionPath+"enable", lifecycleAction(func(ctx context.Context, action packageAction) error {
		return s.Lifecycle.Enable(ctx, action.ID)
	}))
	mux.HandleFunc(actionPath+"disable", lifecycleAction(func(ctx context.Context, action packageAction) error {
		return s.Lifecycle.Disable(ctx, action.ID, action.Confirm)
	}))
	mux.HandleFunc(actionPath+"restart", lifecycleAction(func(ctx context.Context, action packageAction) error {
		return s.Lifecycle.Restart(ctx, action.ID)
	}))
	mux.HandleFunc(actionPath+"uninstall", lifecycleAction(func(ctx context.Context, action packageAction) error {
		return s.Lifecycle.Uninstall(ctx, action.ID, action.Purge, action.Confirm)
	}))
	mux.HandleFunc(actionPath+"pin", lifecycleAction(func(ctx context.Context, action packageAction) error {
		return s.Lifecycle.Pin(ctx, action.ID, action.Constraint)
	}))
	mux.HandleFunc(actionPath+"reload", migrationAction(func(ctx context.Context, action packageAction) error {
		return s.Reload(ctx, action.ID, action.ManualMigrationApproved)
	}))
	mux.HandleFunc(actionPath+"rollback", migrationAction(func(ctx context.Context, action packageAction) error {
		return s.Installer.Rollback(ctx, action.ID, action.Generation, action.Confirm, action.ManualMigrationApproved)
	}))
	mux.HandleFunc(actionPath+"update", s.update)

	mux.HandleFunc("GET "+httpapi.Prefix+"/packages", func(w http.ResponseWriter, r *http.Request) {
		result, err := s.Inventory.ListWithPages(r.Context(), s.pages(s.pageRequest(r, authentication)))
		response.Respond(w, result, err)
	})
}

type packageAction struct {
	ID                      string                  `json:"id"`
	ManualMigrationApproved bool                    `json:"manual_migration_approved"`
	Confirm                 bool                    `json:"confirm"`
	Purge                   components.PurgeScope   `json:"purge"`
	Constraint              string                  `json:"constraint"`
	Generation              string                  `json:"generation"`
	Install                 packages.InstallRequest `json:"install"`
}

// lifecycleAction 拒绝与迁移无关的授权，避免调用方误以为授权已生效。
func lifecycleAction(run func(context.Context, packageAction) error) http.HandlerFunc {
	return migrationAction(func(ctx context.Context, action packageAction) error {
		if action.ManualMigrationApproved {
			return problem.Invalid("manual_migration_approved requires reload, update or rollback")
		}
		return run(ctx, action)
	})
}

// migrationAction 解码允许携带迁移授权的请求，操作成功时返回空对象。
func migrationAction(run func(context.Context, packageAction) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var action packageAction
		if err := response.Decode(r, &action); err != nil {
			response.Respond(w, nil, err)
			return
		}
		response.Respond(w, struct{}{}, run(r.Context(), action))
	}
}

// update 直接处理上传和已构建的包，源码构建返回可查询的任务 ID。
func (s *HTTPHandler) update(w http.ResponseWriter, r *http.Request) {
	if multipartUpload(r) {
		result, err := s.uploadPackage(r, true, false)
		response.Respond(w, result, err)
		return
	}
	var request packageAction
	if err := response.Decode(r, &request); err != nil {
		response.Respond(w, nil, err)
		return
	}
	request.Install.Confirm = request.Confirm
	installation := components.Installation{InstallRequest: request.Install}
	if request.Install.Build {
		taskID, err := s.Tasks.Start("update", func(ctx context.Context, log io.Writer) (any, error) {
			installation.Output = log
			return s.Installer.Update(ctx, request.ID, installation, request.ManualMigrationApproved)
		})
		if err != nil {
			response.Respond(w, nil, err)
			return
		}
		response.RespondTask(w, taskID)
		return
	}

	result, err := s.Installer.Update(r.Context(), request.ID, installation, request.ManualMigrationApproved)
	response.Respond(w, result, err)
}
