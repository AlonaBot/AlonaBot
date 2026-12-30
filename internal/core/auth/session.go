package auth

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
)

// currentSession 返回 Cookie 会话的 CSRF、到期时间和本机首次领取状态，无有效会话时返回未认证。
func (a *Auth) currentSession(w http.ResponseWriter, r *http.Request) {
	// 1. 只接受当前凭证代次的有效 Cookie 会话。
	credential, err := a.credential(r.Context())
	if err != nil {
		a.respondError(w, err)
		return
	}
	session, ok, err := a.cookieSession(r, credential.AuthGeneration)
	if err != nil {
		a.respondError(w, err)
		return
	}
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	// 2. 结合令牌确认状态与连接来源，向浏览器返回领取状态和会话信息。
	confirmed, err := a.confirmed(credential.AuthGeneration)
	if err != nil {
		a.respondError(w, err)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if err := json.NewEncoder(w).Encode(struct {
		BootstrapPending   bool   `json:"bootstrap_pending"`
		FirstConfigPending bool   `json:"first_config_pending"`
		CSRFToken          string `json:"csrf_token"`
		ExpiresAt          int64  `json:"expires_at_unix_ms"`
	}{!credential.CustomToken && !confirmed && a.bootstrapConnection(r), credential.FirstConfigPending, session.CSRFToken, session.ExpiresAt}); err != nil {
		slog.Error(fmt.Sprintf("Failed to write the admin Session response: %v", err), "err", err)
	}
}
