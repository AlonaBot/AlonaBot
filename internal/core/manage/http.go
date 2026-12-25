package manage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/adminapi"
	"github.com/AlonaBot/AlonaBot/internal/core/adminauth"
	"github.com/AlonaBot/AlonaBot/internal/core/profile"
)

// ErrNeedsConfirm 列出需要管理员显式确认的受影响对象。
type ErrNeedsConfirm struct{ Affected []string }

// Error 列出本次操作需要确认的对象。
func (e *ErrNeedsConfirm) Error() string {
	return "confirmation required: " + strings.Join(e.Affected, ", ")
}

// Handler 认证管理请求，并为沙箱静态资源核对签发地址的管理会话。
func (s *Service) Handler(auth *adminauth.Auth) http.Handler {
	// 1. 在同一 ServeMux 中注册管理路由和未匹配时的响应。
	mux := http.NewServeMux()
	s.configRoutes(mux)
	s.secretRoutes(mux, auth)
	s.debugRoutes(mux)
	s.accessRoutes(mux)
	s.policyRoutes(mux)
	s.optionRoutes(mux)
	s.toolRoutes(mux)
	s.settingsRoutes(mux)
	s.sleepRoutes(mux)
	s.instanceRoutes(mux)
	s.conversationRoutes(mux)
	s.logRoutes(mux)
	s.traceRoutes(mux)
	mux.HandleFunc("GET "+adminapi.Prefix+"/usage", s.usage)
	s.jobRoutes(mux)
	s.dataRoutes(mux)
	s.taskRoutes(mux)
	s.liveTaskRoutes(mux)
	s.buildEnvironmentRoutes(mux)
	mux.HandleFunc("GET "+adminapi.Prefix+"/plugins/{id}/generations", s.generations)
	mux.HandleFunc("GET "+adminapi.Prefix+"/instances", s.listInstances)
	mux.HandleFunc("GET "+adminapi.Prefix+"/chats", s.chats)
	mux.HandleFunc("DELETE "+adminapi.Prefix+"/chats", s.deleteChat)
	s.profileRoutes(mux)
	mux.HandleFunc("POST "+adminapi.Prefix+"/diagnostics", s.diagnostics)
	mux.HandleFunc("GET "+adminapi.Prefix+"/core", s.coreInfo)
	mux.HandleFunc("GET "+adminapi.Prefix+"/core/telemetry", s.coreTelemetry)
	s.coreLifecycleRoutes(mux)
	mux.HandleFunc("GET "+adminapi.Prefix+"/core/changelog", s.coreChangelog)
	mux.HandleFunc("GET "+adminapi.Prefix+"/packages/{id}/changelog", s.packageChangelog)
	mux.HandleFunc("GET "+adminapi.Prefix+"/packages/{id}/icon", s.icon)
	mux.HandleFunc("GET "+adminapi.Prefix+"/packages/{id}/examples/{path...}", s.example)
	s.packageRoutes(mux, auth)
	s.adminRoutes(mux)
	s.instanceLifecycleRoutes(mux)

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		respond(w, nil, &validate.Error{Code: pb.ErrorCode_ERROR_CODE_NOT_FOUND, Message: "management endpoint not found"})
	})

	// 2. 统一认证后派发请求。依赖原始路径的入口先接管，其余请求通过路径校验后再交给 ServeMux。
	management := auth.Require(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if path, ok := strings.CutPrefix(r.URL.EscapedPath(), adminapi.Prefix+"/plugins/"); ok {
			if s.dataKVRequest(w, r, path) || s.deleteConversation(w, r, path) || s.setJobPaused(w, r, path) {
				return
			}
		}

		// ServeMux 会清理路径并重定向；在此之前拒绝原始的越界或非规范路径。
		if !validStaticPath(strings.TrimPrefix(r.URL.Path, "/")) {
			respond(w, nil, &validate.Error{Code: pb.ErrorCode_ERROR_CODE_NOT_FOUND, Message: "management endpoint not found"})
			return
		}
		mux.ServeHTTP(w, r)
	}))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, pagePrefix) {
			s.servePage(w, r, auth)
			return
		}
		management.ServeHTTP(w, r)
	})
}

// packageRoutes 注册程序包列表、安装与生命周期操作；源码构建通过后台任务返回结果。
func (s *Service) packageRoutes(mux *http.ServeMux, auth *adminauth.Auth) {
	const previewPath = adminapi.Prefix + "/packages/install/preview"
	install := func(w http.ResponseWriter, r *http.Request) {
		preview := r.URL.Path == previewPath
		if multipartUpload(r) {
			result, err := s.uploadPackage(r, false, preview)
			respond(w, result, err)
			return
		}

		var request InstallRequest
		if err := decode(r, &request); err != nil {
			respond(w, nil, err)
			return
		}

		request.preview = preview
		// 源码构建作为后台任务运行，返回 202 与任务 ID，经 /api/v1/tasks/{id} 查询。
		if request.Build {
			taskID, err := s.startTask("install", func(ctx context.Context, log io.Writer) (any, error) {
				request.log = log
				return s.Install(ctx, request)
			})
			if err != nil {
				respond(w, nil, err)
				return
			}
			respondTask(w, taskID)
			return
		}

		result, err := s.Install(r.Context(), request)
		respond(w, result, err)
	}
	mux.HandleFunc("POST "+adminapi.Prefix+"/packages/install", install)
	mux.HandleFunc("POST "+previewPath, install)

	for _, action := range []string{"enable", "disable", "restart", "uninstall", "pin", "reload", "update", "rollback"} {
		mux.HandleFunc("POST "+adminapi.Prefix+"/packages/"+action, func(w http.ResponseWriter, r *http.Request) {
			if action == "update" && multipartUpload(r) {
				result, err := s.uploadPackage(r, true, false)
				respond(w, result, err)
				return
			}

			var request struct {
				ID                      string         `json:"id"`
				ManualMigrationApproved bool           `json:"manual_migration_approved"`
				Confirm                 bool           `json:"confirm"`
				Purge                   PurgeScope     `json:"purge"`
				Constraint              string         `json:"constraint"`
				Generation              string         `json:"generation"`
				Install                 InstallRequest `json:"install"`
			}
			if err := decode(r, &request); err != nil {
				respond(w, nil, err)
				return
			}
			if request.ManualMigrationApproved && action != "reload" && action != "update" && action != "rollback" {
				respond(w, nil, invalid("manual_migration_approved requires reload, update or rollback"))
				return
			}

			var err error
			switch action {
			case "enable":
				err = s.Enable(r.Context(), request.ID)
			case "disable":
				err = s.Disable(r.Context(), request.ID, request.Confirm)
			case "restart":
				err = s.Restart(r.Context(), request.ID)
			case "uninstall":
				err = s.Uninstall(r.Context(), request.ID, request.Purge, request.Confirm)
			case "pin":
				err = s.Pin(r.Context(), request.ID, request.Constraint)
			case "reload":
				err = s.Reload(r.Context(), request.ID, request.ManualMigrationApproved)
			case "update":
				request.Install.Confirm = request.Confirm
				if request.Install.Build {
					taskID, err := s.startTask("update", func(ctx context.Context, log io.Writer) (any, error) {
						request.Install.log = log
						return s.Update(ctx, request.ID, request.Install, request.ManualMigrationApproved)
					})
					if err != nil {
						respond(w, nil, err)
						return
					}
					respondTask(w, taskID)
					return
				}

				result, err := s.Update(r.Context(), request.ID, request.Install, request.ManualMigrationApproved)
				respond(w, result, err)
				return
			case "rollback":
				err = s.Rollback(r.Context(), request.ID, request.Generation, request.Confirm, request.ManualMigrationApproved)
			}
			respond(w, struct{}{}, err)
		})
	}

	mux.HandleFunc("GET "+adminapi.Prefix+"/packages", func(w http.ResponseWriter, r *http.Request) {
		result, err := s.list(r.Context(), s.pageRequest(r, auth))
		respond(w, result, err)
	})
}

// adminRoutes 注册 Core Admin 列表与增删操作。
func (s *Service) adminRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+adminapi.Prefix+"/admins", func(w http.ResponseWriter, r *http.Request) { respond(w, s.Admins(r.Context()), nil) })
	for _, action := range []string{"add", "remove"} {
		mux.HandleFunc("POST "+adminapi.Prefix+"/admins/"+action, func(w http.ResponseWriter, r *http.Request) {
			var request struct {
				User string `json:"user"`
			}
			if err := decode(r, &request); err != nil {
				respond(w, nil, err)
				return
			}
			var err error
			if action == "add" {
				err = s.AddAdmin(r.Context(), request.User)
			} else {
				err = s.RemoveAdmin(r.Context(), request.User)
			}
			respond(w, struct{}{}, err)
		})
	}
}

// instanceLifecycleRoutes 注册 Adapter 实例的创建、启动、停止和删除操作。
func (s *Service) instanceLifecycleRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST "+adminapi.Prefix+"/instances", func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			PackageID  string          `json:"package_id"`
			InstanceID string          `json:"instance_id"`
			Config     json.RawMessage `json:"config"`
			Confirm    bool            `json:"confirm"`
		}
		if err := decode(r, &request); err != nil {
			respond(w, nil, err)
			return
		}
		respond(w, struct{}{}, s.CreateInstance(r.Context(), request.PackageID, request.InstanceID, request.Config, request.Confirm))
	})

	mux.HandleFunc("POST "+adminapi.Prefix+"/instances/{id}/start", func(w http.ResponseWriter, r *http.Request) {
		respond(w, struct{}{}, s.StartInstance(r.Context(), r.PathValue("id")))
	})
	mux.HandleFunc("POST "+adminapi.Prefix+"/instances/{id}/stop", func(w http.ResponseWriter, r *http.Request) {
		respond(w, struct{}{}, s.StopInstance(r.Context(), r.PathValue("id")))
	})
	mux.HandleFunc("DELETE "+adminapi.Prefix+"/instances/{id}", func(w http.ResponseWriter, r *http.Request) {
		respond(w, struct{}{}, s.DeleteInstance(r.Context(), r.PathValue("id")))
	})
}

// managementErrorBody 保留管理错误的安全消息，以及已提交的配置文件操作结果。
type managementErrorBody struct {
	Code      string `json:"code"`
	Message   string `json:"safe_message"`
	Committed bool   `json:"committed,omitempty"`
	Result    any    `json:"result,omitempty"`
}

// managementHTTPStatus 将管理错误码映射到 HTTP 状态。需要确认或冲突的错误另由 errorResponse 判定。
var managementHTTPStatus = map[pb.ErrorCode]int{
	pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT:       http.StatusBadRequest,
	pb.ErrorCode_ERROR_CODE_NOT_FOUND:              http.StatusNotFound,
	pb.ErrorCode_ERROR_CODE_ALREADY_EXISTS:         http.StatusConflict,
	pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED:      http.StatusForbidden,
	pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION:    http.StatusPreconditionFailed,
	pb.ErrorCode_ERROR_CODE_NEEDS_MANUAL_MIGRATION: http.StatusPreconditionFailed,
	pb.ErrorCode_ERROR_CODE_UNSUPPORTED:            http.StatusNotImplemented,
	pb.ErrorCode_ERROR_CODE_UNAVAILABLE:            http.StatusServiceUnavailable,
}

// errorResponse 把管理错误映射为 HTTP 状态与 JSON 错误体，需要确认时为 409 与 {"affected":[…]}。
func errorResponse(err error) (status int, result any) {
	var confirmation *ErrNeedsConfirm
	if errors.As(err, &confirmation) {
		return http.StatusConflict, struct {
			Affected []string `json:"affected"`
		}{confirmation.Affected}
	}
	var detail *validate.Error
	errors.As(failure(err), &detail)
	var rateLimited *githubRateLimited
	if errors.As(err, &rateLimited) {
		return http.StatusTooManyRequests, struct {
			Code    string `json:"code"`
			Message string `json:"safe_message"`
			RetryAt string `json:"retry_at"`
		}{"GITHUB_RATE_LIMITED", detail.Message, rateLimited.retryAt.Format(time.RFC3339Nano)}
	}
	var tokenInvalid *githubTokenInvalid
	if errors.As(err, &tokenInvalid) {
		return http.StatusPreconditionFailed, managementErrorBody{Code: "GITHUB_TOKEN_INVALID", Message: detail.Message}
	}
	status = managementHTTPStatus[detail.Code]
	if status == 0 {
		status = http.StatusInternalServerError
	}

	var conflict *configConflict
	if errors.As(err, &conflict) {
		status = http.StatusConflict
	}
	var lifecycleBusy *lifecycleConflict
	if errors.As(err, &lifecycleBusy) {
		status = http.StatusConflict
	}
	return status, managementErrorBody{
		Code:    strings.TrimPrefix(detail.Code.String(), "ERROR_CODE_"),
		Message: managementSafeMessage(err, detail),
	}
}

// managementSafeMessage 省略单条类型化错误的重复错误码，保留包装与聚合中的完整原因。
func managementSafeMessage(err error, detail *validate.Error) string {
	if message := err.Error(); message != detail.Error() {
		return message
	}
	return detail.Message
}

// decode 严格解码单个 JSON 请求，拒绝未知字段及尾随值。
func decode(r *http.Request, target any) error {
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return invalid("invalid request JSON: " + err.Error())
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return invalid("request must contain one JSON object")
	}
	return nil
}

// respond 写入管理结果或错误；配置文件写入已提交时在错误体中保留结果。
func respond(w http.ResponseWriter, result any, err error) {
	status := http.StatusOK
	if err != nil {
		code, body := errorResponse(err)
		var committed *profile.CommittedError
		if detail, ok := body.(managementErrorBody); ok && errors.As(err, &committed) {
			detail.Committed, detail.Result = true, result
			body = detail
		}
		status, result = code, body
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(result); err != nil {
		slog.Error(fmt.Sprintf("Failed to write the management response: %v", err), "error", err)
	}
}

// respondCached 沿用 respond 的错误响应和成功正文末尾的换行，仅对成功结果启用缓存。
func respondCached(w http.ResponseWriter, r *http.Request, result any, err error) {
	if err != nil {
		respond(w, result, err)
		return
	}
	var body bytes.Buffer
	if err := json.NewEncoder(&body).Encode(result); err != nil {
		respond(w, nil, err)
		return
	}
	serveCachedJSON(w, r, body.Bytes())
}

// serveCachedJSON 按实际发送的 JSON 字节生成强 ETag，由 ServeContent 处理条件请求。
func serveCachedJSON(w http.ResponseWriter, r *http.Request, raw []byte) {
	w.Header().Set("ETag", fmt.Sprintf(`"%x"`, sha256.Sum256(raw)))
	w.Header().Set("Cache-Control", "private, no-cache")
	w.Header().Set("Content-Type", "application/json")
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(raw))
}
