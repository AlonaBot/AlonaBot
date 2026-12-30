package auth

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/core/state/admin"
	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
)

const (
	sessionLifetime   = 8 * time.Hour       // 固定管理会话期限。
	rememberLifetime  = 30 * 24 * time.Hour // 登录时选择「保持登录」的会话期限。
	adminCookie       = "alonabot_admin"
	secureAdminCookie = "__Host-" + adminCookie
	csrfHeader        = "X-Alonabot-CSRF"
)

// Auth 校验管理与插件路由请求的凭证、持久会话与浏览器 CSRF。
// 构造后只读取配置；credentials 串行化令牌校验、会话创建与令牌替换。
type Auth struct {
	credentials    sync.Mutex
	store          *admin.Store
	now            func() time.Time
	baseURL        url.URL
	secure         bool
	firstTokenPath string
}

// New 使用已校验的管理 Base URL 构造认证入口。
// HTTPS 决定 Cookie 的 Secure 属性与 __Host- 前缀；now 提供会话时钟。
// dataDir 下的凭据文件供本机 CLI 和首次领取读取。
func New(st *admin.Store, now func() time.Time, adminBaseURL *url.URL, dataDir string) *Auth {
	return &Auth{store: st, now: now, baseURL: *adminBaseURL, secure: adminBaseURL.Scheme == "https", firstTokenPath: filepath.Join(dataDir, FirstTokenFile)}
}

// Routes 注册受控主机上的登录、当前会话、登出与令牌更换接口。
func (a *Auth) Routes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/auth/login", a.login)
	mux.HandleFunc("POST /api/auth/bootstrap", a.bootstrap)
	mux.HandleFunc("POST /api/auth/bootstrap/confirm", a.confirmBootstrap)
	mux.HandleFunc("POST /api/auth/bootstrap/configure", a.configureBootstrap)
	mux.HandleFunc("GET /api/auth/session", a.currentSession)
	mux.Handle("POST /api/auth/logout", a.Require(http.HandlerFunc(a.logout)))
	mux.Handle("POST /api/auth/token/rotate", a.Require(http.HandlerFunc(a.rotateToken)))
}

// Require 允许当前 Bearer 凭证或有效管理 Cookie；Cookie 的变更请求须通过 CSRF 与 Origin 校验。
func (a *Auth) Require(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		credential, err := a.credential(r.Context())
		if err != nil {
			a.respondError(w, err)
			return
		}
		ok, err := a.authorized(r, credential)
		if err != nil {
			a.respondError(w, err)
			return
		}
		if !ok {
			w.Header().Set(wire.HeaderAuthFailure, "1")
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// Authorize 校验管理身份并从转发副本剔除所有管理凭证，保留平台认证头。
func (a *Auth) Authorize(r *http.Request, header http.Header) (bool, error) {
	credential, err := a.credential(r.Context())
	if errors.Is(err, ErrNotInitialized) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	values := header.Values("Authorization")
	header.Del("Authorization")
	for _, value := range values {
		scheme, token, ok := strings.Cut(strings.TrimSpace(value), " ")
		if ok && strings.EqualFold(scheme, "Bearer") && matchesToken(strings.TrimSpace(token), credential.TokenSHA256) {
			continue
		}
		header.Add("Authorization", value)
	}
	return a.authorized(r, credential)
}

// Lookup 返回当前有效 Cookie 会话及其到期时刻。
// 无效凭证返回 ok=false，状态库故障用 slog 记录。
func (a *Auth) Lookup(r *http.Request) (sessionID string, expiresAt time.Time, ok bool) {
	credential, err := a.credential(r.Context())
	if err != nil {
		a.lookupError(err)
		return "", time.Time{}, false
	}
	session, ok, err := a.cookieSession(r, credential.AuthGeneration)
	if err != nil {
		a.lookupError(err)
	}
	if !ok || err != nil {
		return "", time.Time{}, false
	}
	return session.SessionID, time.UnixMilli(session.ExpiresAt), true
}

// Valid 检查会话存在、尚未到期且认证代次仍匹配。
func (a *Auth) Valid(sessionID string) bool {
	if sessionID == "" {
		return false
	}
	ctx := context.Background()
	credential, err := a.credential(ctx)
	if err != nil {
		a.lookupError(err)
		return false
	}
	_, ok, err := a.session(ctx, sessionID, credential.AuthGeneration)
	if err != nil {
		a.lookupError(err)
	}
	return ok && err == nil
}

// reauthenticate 在轮换令牌的锁内再次核对管理身份与当前令牌。
func (a *Auth) reauthenticate(r *http.Request, token string) bool {
	credential, err := a.credential(r.Context())
	if err != nil {
		a.lookupError(err)
		return false
	}
	ok, err := a.authorized(r, credential)
	if err != nil {
		a.lookupError(err)
		return false
	}
	return ok && matchesToken(token, credential.TokenSHA256)
}

// login 校验来源和管理凭证，建立浏览器管理会话并签发 Cookie。
func (a *Auth) login(w http.ResponseWriter, r *http.Request) {
	// 1. 登录本身使用受控 Origin 防止跨站提交凭证。
	if !a.validOrigin(r) {
		a.loginFailed(r)
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		a.loginFailed(r)
		http.Error(w, "expected application/json", http.StatusUnsupportedMediaType)
		return
	}
	var input struct {
		Token    string `json:"token"`
		Remember bool   `json:"remember"`
	}
	decoder := json.NewDecoder(r.Body)
	if err := decoder.Decode(&input); err != nil {
		a.loginFailed(r)
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		a.loginFailed(r)
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	// 请求体读完才持锁，避免慢请求占住凭证轮换；旧令牌的会话创建与轮换互斥。
	a.credentials.Lock()
	defer a.credentials.Unlock()
	credential, err := a.credential(r.Context())
	if err != nil {
		a.loginFailed(r)
		a.respondError(w, err)
		return
	}
	if !matchesToken(input.Token, credential.TokenSHA256) {
		a.loginFailed(r)
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	// 2. 固定期限和代次随会话持久化，成功后才向浏览器发出 Cookie。
	now := a.now()
	// 保持登录时会话更长且 Cookie 持久；否则 Cookie 随浏览器关闭失效，服务端仍按固定期限过期。
	lifetime := sessionLifetime
	if input.Remember {
		lifetime = rememberLifetime
	}
	session := admin.Session{Persistent: input.Remember, SessionID: randomToken(), CSRFToken: randomToken(), AuthGeneration: credential.AuthGeneration, ExpiresAt: now.Add(lifetime).UnixMilli()}
	if err := a.store.CreateSession(r.Context(), session, now.UnixMilli()); err != nil {
		a.loginFailed(r)
		a.respondError(w, err)
		return
	}
	cookie := a.cookie(session.SessionID)
	if input.Remember {
		cookie.Expires = time.UnixMilli(session.ExpiresAt)
	}
	http.SetCookie(w, cookie)
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(struct {
		CSRFToken string `json:"csrf_token"`
	}{session.CSRFToken}); err != nil {
		slog.Error(fmt.Sprintf("Failed to write the admin login response: %v", err), "err", err)
	}
}

// logout 删除当前 Cookie 对应的会话。删除失败时保留 Cookie 并返回错误。
func (a *Auth) logout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(a.cookieName()); err == nil && cookie.Value != "" {
		if err := a.store.DeleteSession(r.Context(), cookie.Value); err != nil {
			a.respondError(w, err)
			return
		}
	}
	cookie := a.cookie("")
	cookie.MaxAge = -1
	http.SetCookie(w, cookie)
	w.WriteHeader(http.StatusNoContent)
}

// credential 读取当前管理凭证，未初始化时返回 ErrNotInitialized。
func (a *Auth) credential(ctx context.Context) (admin.Credential, error) {
	credential, err := a.store.Credential(ctx)
	if errors.Is(err, database.ErrNotFound) {
		return credential, ErrNotInitialized
	}
	return credential, err
}

// authorized 优先验证 Bearer 凭证，再验证当前代次的 Cookie 会话及写请求的来源和 CSRF。
func (a *Auth) authorized(r *http.Request, credential admin.Credential) (bool, error) {
	scheme, token, found := strings.Cut(r.Header.Get("Authorization"), " ")
	if found && strings.EqualFold(scheme, "Bearer") && matchesToken(token, credential.TokenSHA256) {
		return true, nil
	}
	session, ok, err := a.cookieSession(r, credential.AuthGeneration)
	if !ok || err != nil {
		return false, err
	}
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return true, nil
	}
	return a.validOrigin(r) && subtle.ConstantTimeCompare([]byte(r.Header.Get(csrfHeader)), []byte(session.CSRFToken)) == 1, nil
}

// cookieSession 用管理 Cookie 查询指定凭证代次的会话，缺少 Cookie 时返回未找到。
func (a *Auth) cookieSession(r *http.Request, generation int64) (admin.Session, bool, error) {
	cookie, err := r.Cookie(a.cookieName())
	if err != nil || cookie.Value == "" {
		return admin.Session{}, false, nil
	}
	return a.session(r.Context(), cookie.Value, generation)
}

// session 读取指定管理会话，已过期或代次不符时返回无效。
func (a *Auth) session(ctx context.Context, id string, generation int64) (admin.Session, bool, error) {
	session, err := a.store.Session(ctx, id)
	if errors.Is(err, database.ErrNotFound) {
		return session, false, nil
	}
	if err != nil {
		return session, false, err
	}
	return session, session.AuthGeneration == generation && a.now().UnixMilli() < session.ExpiresAt, nil
}

// matchesToken 以恒时比较核对令牌摘要。
func matchesToken(token string, expected []byte) bool {
	digest := sha256.Sum256([]byte(token))
	return subtle.ConstantTimeCompare(digest[:], expected) == 1
}

// validOrigin 校验请求 Origin 的格式、协议、主机和端口是否与管理入口匹配。
func (a *Auth) validOrigin(r *http.Request) bool {
	origin, err := url.Parse(r.Header.Get("Origin"))
	if err != nil {
		return false
	}
	if origin.User != nil || origin.Path != "" || origin.RawQuery != "" || origin.Fragment != "" {
		return false
	}
	return origin.Scheme == a.baseURL.Scheme && strings.EqualFold(origin.Hostname(), a.baseURL.Hostname()) && originPort(origin) == originPort(&a.baseURL)
}

// originPort 返回显式端口，缺省时按 HTTP 或 HTTPS 补齐。
func originPort(u *url.URL) string {
	if u.Port() == "" {
		if u.Scheme == "https" {
			return "443"
		}
		if u.Scheme == "http" {
			return "80"
		}
		return ""
	}
	port, err := strconv.ParseUint(u.Port(), 10, 16)
	if err != nil {
		return ""
	}
	return strconv.FormatUint(port, 10)
}

// cookieName 根据是否启用安全 Cookie 选择浏览器会话名称。
func (a *Auth) cookieName() string {
	if a.secure {
		return secureAdminCookie
	}
	return adminCookie
}

// cookie 组装当前入口的管理 Cookie，调用方设置生命周期。
func (a *Auth) cookie(value string) *http.Cookie {
	return &http.Cookie{Name: a.cookieName(), Value: value, Path: "/", Secure: a.secure, HttpOnly: true, SameSite: http.SameSiteStrictMode}
}

// loginFailed 记录登录失败的来源地址，省略提交的凭证。
func (a *Auth) loginFailed(r *http.Request) {
	slog.Info(fmt.Sprintf("Admin login failed for a request from %s", r.RemoteAddr), "remote_addr", r.RemoteAddr)
}

// lookupError 记录凭证读取错误，首次初始化前的缺失无需记录。
func (a *Auth) lookupError(err error) {
	if !errors.Is(err, ErrNotInitialized) {
		slog.Error(fmt.Sprintf("Failed to read admin authentication: %v", err), "err", err)
	}
}

// respondError 将凭证缺失或存储错误写为管理 HTTP 错误，内部原因只写入日志。
func (a *Auth) respondError(w http.ResponseWriter, err error) {
	if errors.Is(err, ErrNotInitialized) {
		http.Error(w, ErrNotInitialized.Error(), http.StatusServiceUnavailable)
		return
	}
	slog.Error(fmt.Sprintf("Admin authentication failed: %v", err), "err", err)
	http.Error(w, "internal server error", http.StatusInternalServerError)
}
