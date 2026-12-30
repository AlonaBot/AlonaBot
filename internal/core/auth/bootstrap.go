package auth

import (
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/core/state/admin"
)

// routeTable 是 Linux 内核导出的 IPv4 路由表。
const routeTable = "/proc/net/route"

// containerGateway 返回容器的 IPv4 默认网关；只在 ALONABOT_CONTAINER=1 时调用，测试可替换。
var containerGateway = func() (netip.Addr, error) {
	raw, err := os.ReadFile(routeTable)
	if err != nil {
		return netip.Addr{}, err
	}
	return defaultGateway(raw)
}

// defaultGateway 从 /proc/net/route 的文本中找出目标与掩码均为 0 且带 RTF_GATEWAY 的路由。
// 内核以主机字节序的十六进制输出地址，Linux 支持的容器平台均为小端序。
func defaultGateway(table []byte) (netip.Addr, error) {
	const gatewayFlag = 0x2 // RTF_GATEWAY
	for _, line := range strings.Split(string(table), "\n")[1:] {
		fields := strings.Fields(line)
		if len(fields) < 8 || fields[1] != "00000000" || fields[7] != "00000000" {
			continue
		}
		flags, err := strconv.ParseUint(fields[3], 16, 32)
		if err != nil || flags&gatewayFlag == 0 {
			continue
		}
		raw, err := hex.DecodeString(fields[2])
		if err != nil || len(raw) != 4 {
			return netip.Addr{}, fmt.Errorf("parse default gateway %q", fields[2])
		}
		return netip.AddrFrom4([4]byte{raw[3], raw[2], raw[1], raw[0]}), nil
	}
	return netip.Addr{}, errors.New("no IPv4 default route")
}

// bootstrapConnection 检查当前连接的来源地址、请求 Host 和转发头。
// ALONABOT_CONTAINER=1 时额外接受容器默认网关地址，以支持宿主机经端口发布访问。
// Origin 仍由 localBootstrap 核对。
func (a *Auth) bootstrapConnection(r *http.Request) bool {
	// 1. 接受回环来源。容器模式下也接受默认网关地址。
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	remote, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	remote = remote.Unmap()
	if !remote.IsLoopback() {
		if os.Getenv("ALONABOT_CONTAINER") != "1" {
			return false
		}
		gateway, err := containerGateway()
		if err != nil {
			slog.Warn(fmt.Sprintf("Failed to read the container default gateway: %v", err), "error", err)
			return false
		}
		if remote != gateway {
			return false
		}
	}

	// 2. 请求 Host 必须是回环地址，主机名和端口还须匹配管理入口。
	target := a.baseURL
	target.Host = r.Host
	if !strings.EqualFold(target.Hostname(), "localhost") && !net.ParseIP(target.Hostname()).IsLoopback() {
		return false
	}
	if !strings.EqualFold(target.Hostname(), a.baseURL.Hostname()) || originPort(&target) != originPort(&a.baseURL) {
		return false
	}

	// 3. 拒绝 Forwarded、X-Forwarded-* 和 X-Real-IP 请求头。
	for name := range r.Header {
		if strings.EqualFold(name, "Forwarded") || strings.HasPrefix(strings.ToLower(name), "x-forwarded-") || strings.EqualFold(name, "X-Real-IP") {
			return false
		}
	}

	return true
}

// localBootstrap 要求本机连接与同源请求同时成立。
func (a *Auth) localBootstrap(r *http.Request) bool {
	return a.bootstrapConnection(r) && a.validOrigin(r)
}

// bootstrap 向本机同源浏览器返回尚未确认的管理令牌，同时创建与当前凭证代次绑定的会话。
func (a *Auth) bootstrap(w http.ResponseWriter, r *http.Request) {
	// 1. 仅同源本机请求可领取，响应不允许缓存。
	w.Header().Set("Cache-Control", "no-store")
	if !a.localBootstrap(r) {
		http.Error(w, "local same-origin connection required", http.StatusForbidden)
		return
	}

	// 2. 持有凭证锁核对代次与令牌文件，防止并发重置后发布旧令牌。
	a.credentials.Lock()
	defer a.credentials.Unlock()
	credential, err := a.credential(r.Context())
	if err != nil {
		a.respondError(w, err)
		return
	}
	confirmed, err := a.confirmed(credential.AuthGeneration)
	if err != nil {
		a.respondError(w, err)
		return
	}
	if confirmed || credential.CustomToken {
		http.Error(w, "admin token already confirmed", http.StatusConflict)
		return
	}

	raw, err := os.ReadFile(a.firstTokenPath)
	if err != nil {
		a.respondError(w, fmt.Errorf("read admin token; run admin token reset if missing: %w", err))
		return
	}
	token := strings.TrimSpace(string(raw))
	if !matchesToken(token, credential.TokenSHA256) {
		a.respondError(w, fmt.Errorf("admin token file does not match current credential; run admin token reset"))
		return
	}

	// 3. 先保存凭证代次绑定的会话，再下发 Cookie、令牌和 CSRF。
	now := a.now()
	session := admin.Session{Persistent: true, SessionID: randomToken(), CSRFToken: randomToken(), AuthGeneration: credential.AuthGeneration, ExpiresAt: now.Add(sessionLifetime).UnixMilli()}
	if err := a.store.CreateSession(r.Context(), session, now.UnixMilli()); err != nil {
		a.respondError(w, err)
		return
	}

	cookie := a.cookie(session.SessionID)
	cookie.Expires = time.UnixMilli(session.ExpiresAt)
	http.SetCookie(w, cookie)
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(struct {
		FirstConfigPending bool   `json:"first_config_pending"`
		Token              string `json:"token"`
		CSRFToken          string `json:"csrf_token"`
	}{credential.FirstConfigPending, token, session.CSRFToken}); err != nil {
		slog.Error(fmt.Sprintf("Failed to write the bootstrap response: %v", err), "err", err)
	}
}

// confirmBootstrap 验证同源 Cookie 会话与 CSRF，并持久确认当前凭证代次。
func (a *Auth) confirmBootstrap(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	a.credentials.Lock()
	defer a.credentials.Unlock()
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
	if !ok || !a.validOrigin(r) || subtle.ConstantTimeCompare([]byte(r.Header.Get(csrfHeader)), []byte(session.CSRFToken)) != 1 {
		http.Error(w, "session and CSRF required", http.StatusForbidden)
		return
	}
	if err := a.confirmGeneration(session.AuthGeneration); err != nil {
		slog.Error(fmt.Sprintf("Failed to confirm the admin token: %v", err), "err", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if err := a.store.CompleteFirstConfig(r.Context()); err != nil {
		a.respondError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// confirmed 将磁盘确认记录与当前代次精确比较，旧记录在轮换后自然失效。
func (a *Auth) confirmed(generation int64) (bool, error) {
	raw, err := os.ReadFile(a.firstTokenPath + ".confirmed")
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read admin token confirmation: %w", err)
	}
	confirmed, err := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64)
	if err != nil {
		return false, fmt.Errorf("parse admin token confirmation: %w", err)
	}
	return confirmed == generation, nil
}

// confirmGeneration 原子发布当前凭证代次的首次领取确认标记。
func (a *Auth) confirmGeneration(generation int64) (err error) {
	file, err := os.CreateTemp(filepath.Dir(a.firstTokenPath), ".admin-confirm-*")
	if err != nil {
		return fmt.Errorf("prepare admin token confirmation: %w", err)
	}
	defer func() { err = errors.Join(err, removeTemporary(file.Name())) }()
	_, writeErr := fmt.Fprintln(file, generation)
	syncErr := file.Sync()
	if err := errors.Join(writeErr, syncErr, file.Close()); err != nil {
		return fmt.Errorf("write admin token confirmation: %w", err)
	}
	return os.Rename(file.Name(), a.firstTokenPath+".confirmed")
}

// removeTemporary 删除临时领取文件，文件已消失时视为清理完成。
func removeTemporary(name string) error {
	err := os.Remove(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// configureBootstrap 仅在部署首次配置时更换管理令牌。
func (a *Auth) configureBootstrap(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var input struct {
		Token        string `json:"token"`
		Confirmation string `json:"confirmation"`
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		http.Error(w, "invalid request JSON", http.StatusBadRequest)
		return
	}
	if _, err := decoder.Token(); err != io.EOF {
		http.Error(w, "request must contain one JSON object", http.StatusBadRequest)
		return
	}

	a.credentials.Lock()
	defer a.credentials.Unlock()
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
	if !ok || !a.validOrigin(r) || subtle.ConstantTimeCompare([]byte(r.Header.Get(csrfHeader)), []byte(session.CSRFToken)) != 1 {
		http.Error(w, "session and CSRF required", http.StatusForbidden)
		return
	}
	if !credential.FirstConfigPending {
		http.Error(w, "initial configuration already completed", http.StatusConflict)
		return
	}
	input.Token = strings.TrimSpace(input.Token)
	input.Confirmation = strings.TrimSpace(input.Confirmation)
	if input.Token == "" || input.Token != input.Confirmation {
		http.Error(w, "a non-empty matching token and confirmation are required", http.StatusBadRequest)
		return
	}

	// 更换会话标识和 CSRF，保留当前浏览器原有的到期时间和持久化选择。
	newSession := admin.Session{SessionID: randomToken(), CSRFToken: randomToken(), AuthGeneration: credential.AuthGeneration + 1, ExpiresAt: session.ExpiresAt, Persistent: session.Persistent}
	if _, err := resetToken(r.Context(), a.store, filepath.Dir(a.firstTokenPath), input.Token, true, &newSession); err != nil {
		a.respondError(w, err)
		return
	}
	cookie := a.cookie(newSession.SessionID)
	if newSession.Persistent {
		cookie.Expires = time.UnixMilli(newSession.ExpiresAt)
	}
	http.SetCookie(w, cookie)
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(struct {
		CSRFToken string `json:"csrf_token"`
	}{newSession.CSRFToken}); err != nil {
		slog.Error(fmt.Sprintf("Failed to write the first admin configuration response: %v", err), "err", err)
	}
}
