package response

import (
	"bytes"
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
	"github.com/AlonaBot/AlonaBot/internal/core/config/apply"
	"github.com/AlonaBot/AlonaBot/internal/core/github"
	"github.com/AlonaBot/AlonaBot/internal/core/lifecycle"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/profile"
)

// ErrorBody 保留管理错误的安全消息，以及已提交的配置文件操作结果。
type ErrorBody struct {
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

// ErrorResponse 把管理错误映射为 HTTP 状态与 JSON 错误体，需要确认时为 409 与 {"affected":[…]}。
func ErrorResponse(err error) (status int, result any) {
	var confirmation *problem.ErrNeedsConfirm
	if errors.As(err, &confirmation) {
		return http.StatusConflict, struct {
			Affected []string `json:"affected"`
		}{confirmation.Affected}
	}
	var detail *validate.Error
	errors.As(problem.Failure(err), &detail)
	var rateLimited *github.RateLimited
	if errors.As(err, &rateLimited) {
		return http.StatusTooManyRequests, struct {
			Code    string `json:"code"`
			Message string `json:"safe_message"`
			RetryAt string `json:"retry_at"`
		}{"GITHUB_RATE_LIMITED", detail.Message, rateLimited.RetryAt.Format(time.RFC3339Nano)}
	}
	var tokenInvalid *github.TokenInvalid
	if errors.As(err, &tokenInvalid) {
		return http.StatusPreconditionFailed, ErrorBody{Code: "GITHUB_TOKEN_INVALID", Message: detail.Message}
	}
	status = managementHTTPStatus[detail.Code]
	if status == 0 {
		status = http.StatusInternalServerError
	}

	var conflict *apply.Conflict
	if errors.As(err, &conflict) {
		status = http.StatusConflict
	}
	var lifecycleBusy *lifecycle.Conflict
	if errors.As(err, &lifecycleBusy) {
		status = http.StatusConflict
	}
	return status, ErrorBody{
		Code:    strings.TrimPrefix(detail.Code.String(), "ERROR_CODE_"),
		Message: problem.ManagementSafeMessage(err, detail),
	}
}

// Decode 严格解码单个 JSON 请求，拒绝未知字段及尾随值。
func Decode(r *http.Request, target any) error {
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return problem.Invalid("invalid request JSON: " + err.Error())
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return problem.Invalid("request must contain one JSON object")
	}
	return nil
}

// Respond 写入管理结果或错误；配置文件写入已提交时在错误体中保留结果。
func Respond(w http.ResponseWriter, result any, err error) {
	status := http.StatusOK
	if err != nil {
		code, body := ErrorResponse(err)
		var committed *profile.CommittedError
		if detail, ok := body.(ErrorBody); ok && errors.As(err, &committed) {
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

// RespondCached 沿用 respond 的错误响应和成功正文末尾的换行，仅对成功结果启用缓存。
func RespondCached(w http.ResponseWriter, r *http.Request, result any, err error) {
	if err != nil {
		Respond(w, result, err)
		return
	}
	var body bytes.Buffer
	if err := json.NewEncoder(&body).Encode(result); err != nil {
		Respond(w, nil, err)
		return
	}
	ServeCachedJSON(w, r, body.Bytes())
}

// ServeCachedJSON 按实际发送的 JSON 字节生成强 ETag，由 ServeContent 处理条件请求。
func ServeCachedJSON(w http.ResponseWriter, r *http.Request, raw []byte) {
	w.Header().Set("ETag", fmt.Sprintf(`"%x"`, sha256.Sum256(raw)))
	w.Header().Set("Cache-Control", "private, no-cache")
	w.Header().Set("Content-Type", "application/json")
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(raw))
}
