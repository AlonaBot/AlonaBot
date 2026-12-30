package auth

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
)

// rotateToken 校验替换令牌并切换凭证代次，原有管理会话随代次失效。
func (a *Auth) rotateToken(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")

	// 1. 在凭证锁外读取完整请求，管理认证和 CSRF 已由 Require 检查。
	var input struct {
		Token        string  `json:"token"`
		NewToken     *string `json:"new_token"`
		Confirmation *string `json:"confirmation"`
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		rotationError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "invalid request JSON: "+err.Error())
		return
	}
	if _, err := decoder.Token(); err != io.EOF {
		rotationError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "request must contain one JSON object")
		return
	}

	// 2. 再认证与替换共用一把锁，并发请求必须核对轮换后的当前令牌。
	a.credentials.Lock()
	defer a.credentials.Unlock()
	if !a.reauthenticate(r, input.Token) {
		rotationError(w, http.StatusForbidden, "PERMISSION_DENIED", "admin token reauthentication failed")
		return
	}
	custom := input.NewToken != nil || input.Confirmation != nil
	var token string
	if custom {
		if input.NewToken == nil || input.Confirmation == nil || strings.TrimSpace(*input.NewToken) == "" || strings.TrimSpace(*input.NewToken) != strings.TrimSpace(*input.Confirmation) {
			rotationError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "a non-empty matching token and confirmation are required")
			return
		}
		token = strings.TrimSpace(*input.NewToken)
	} else {
		token = randomToken()
	}
	_, err := resetToken(r.Context(), a.store, filepath.Dir(a.firstTokenPath), token, custom, nil)
	if err != nil {
		a.respondError(w, err)
		return
	}

	// 3. 事务已撤销全部会话，仅随机生成的令牌需要回显。
	cookie := a.cookie("")
	cookie.MaxAge = -1
	http.SetCookie(w, cookie)
	if custom {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(struct {
		Token string `json:"token"`
	}{token}); err != nil {
		slog.Error(fmt.Sprintf("Failed to write the admin token rotation response: %v", err), "err", err)
	}
}

// rotationError 写出令牌轮换 API 的结构化 HTTP 错误。
func rotationError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(struct {
		Code    string `json:"code"`
		Message string `json:"safe_message"`
	}{code, message}); err != nil {
		slog.Error(fmt.Sprintf("Failed to write the admin token rotation error response: %v", err), "err", err)
	}
}
