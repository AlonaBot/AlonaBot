// Package response 提供管理 HTTP 与固定服务的响应编码。
package response

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"

	"github.com/AlonaBot/AlonaBot/internal/core/problem"
)

// DecodeOptional 允许空请求体或单个严格 JSON 对象，兼容无字段 POST 端点。
func DecodeOptional(r *http.Request, target any) error {
	if r.Body == nil {
		return nil
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}
		return problem.Invalid("invalid request JSON: " + err.Error())
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return problem.Invalid("request must contain one JSON object")
	}
	return nil
}

// RespondAccepted 写出已接纳的 JSON 响应，支持时立即刷新到客户端。
func RespondAccepted(w http.ResponseWriter, result any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	if err := json.NewEncoder(w).Encode(result); err != nil {
		slog.Error(fmt.Sprintf("Failed to write the accepted management response: %v", err), "error", err)
	}
	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
	}
}
