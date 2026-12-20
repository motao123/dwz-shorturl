package handler

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"dwz-admin/internal/config"
	"dwz-admin/internal/pkg"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

// OIDC / SSO login endpoints (v1.17).
//
// The browser flow is stateless on the server: state, nonce, PKCE verifier and
// the post-login redirect target travel in an HMAC-signed HttpOnly cookie that
// is scoped to the OIDC callback path and expires after 10 minutes.

const (
	oidcStateCookieName = "dwz_oidc_state"
	oidcStateCookiePath = "/admin/api/auth/oidc"
	oidcStateTTL        = 10 * time.Minute
	oidcDefaultRedirect = "/admin/dashboard"
)

type oidcStatePayload struct {
	State     string `json:"s"`
	Nonce     string `json:"n"`
	Verifier  string `json:"v"`
	Redirect  string `json:"r"`
	ExpiresAt int64  `json:"e"`
}

func oidcRandomToken(nBytes int) (string, error) {
	buf := make([]byte, nBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// signOIDCState encodes and authenticates the state payload:
// base64url(json) + "." + base64url(HMAC-SHA256(secret, base64url(json))).
func signOIDCState(p oidcStatePayload, secret string) (string, error) {
	if strings.TrimSpace(secret) == "" {
		return "", fmt.Errorf("OIDC state signing secret is not configured")
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	body := base64.RawURLEncoding.EncodeToString(raw)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	return body + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

func parseOIDCState(token, secret string) (*oidcStatePayload, error) {
	if strings.TrimSpace(secret) == "" {
		return nil, fmt.Errorf("OIDC state signing secret is not configured")
	}
	parts := strings.SplitN(token, ".", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return nil, fmt.Errorf("malformed state cookie")
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, fmt.Errorf("malformed state signature")
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(parts[0]))
	if !hmac.Equal(sig, mac.Sum(nil)) {
		return nil, fmt.Errorf("state signature mismatch")
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, fmt.Errorf("malformed state payload")
	}
	var p oidcStatePayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, fmt.Errorf("malformed state json")
	}
	if p.State == "" || p.Verifier == "" {
		return nil, fmt.Errorf("incomplete state payload")
	}
	return &p, nil
}

// sanitizeOIDCRedirect limits post-login redirects to admin console paths so a
// crafted ?redirect= cannot turn the callback into an open redirect.
func sanitizeOIDCRedirect(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || !strings.HasPrefix(raw, "/admin") || strings.HasPrefix(raw, "//") {
		return oidcDefaultRedirect
	}
	if strings.ContainsAny(raw, "\r\n\\") {
		return oidcDefaultRedirect
	}
	if u, err := url.Parse(raw); err != nil || u.IsAbs() || u.Host != "" {
		return oidcDefaultRedirect
	}
	return raw
}

func truncateRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}

// OIDCStatusResponse is returned by GET /admin/api/auth/oidc/status.
type OIDCStatusResponse struct {
	Enabled     bool   `json:"enabled"`
	DisplayName string `json:"display_name"`
	LoginURL    string `json:"login_url"`
}

// OIDCHandler serves the public OIDC login endpoints.
type OIDCHandler struct {
	svc      service.OIDCService
	sessions AdminSessionStore
	auditSvc service.AuditService
	logger   *zap.Logger
	baseURL  func() string
	secretFn func() string
}

func NewOIDCHandler(svc service.OIDCService, sessions AdminSessionStore, auditSvc service.AuditService) *OIDCHandler {
	return &OIDCHandler{svc: svc, sessions: sessions, auditSvc: auditSvc}
}

// WithBaseURL wires the configured public base URL (used to build the OIDC
// redirect_uri); empty falls back to the request scheme/host.
func (h *OIDCHandler) WithBaseURL(fn func() string) *OIDCHandler {
	h.baseURL = fn
	return h
}

// WithLogger attaches a logger for callback failures (the browser only sees a
// generic message, operators need the actionable detail).
func (h *OIDCHandler) WithLogger(l *zap.Logger) *OIDCHandler {
	h.logger = l
	return h
}

// WithStateSecret overrides the HMAC key sealing the state cookie (tests).
func (h *OIDCHandler) WithStateSecret(fn func() string) *OIDCHandler {
	h.secretFn = fn
	return h
}

func (h *OIDCHandler) stateSecret() string {
	if h.secretFn != nil {
		return h.secretFn()
	}
	if cfg := config.Get(); cfg != nil {
		if cfg.JWT.Secret != "" {
			return cfg.JWT.Secret
		}
		return cfg.JWT.MemberSecret
	}
	return ""
}

func (h *OIDCHandler) callbackURL(c *gin.Context) string {
	base := ""
	if h.baseURL != nil {
		base = strings.TrimSpace(h.baseURL())
	}
	if base == "" {
		scheme := "http"
		if pkg.RequestIsHTTPS(c) {
			scheme = "https"
		}
		base = scheme + "://" + c.Request.Host
	}
	return strings.TrimRight(base, "/") + "/admin/api/auth/oidc/callback"
}

func (h *OIDCHandler) setStateCookie(c *gin.Context, value string) {
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(oidcStateCookieName, value, int(oidcStateTTL.Seconds()), oidcStateCookiePath, "", pkg.RequestIsHTTPS(c), true)
}

func (h *OIDCHandler) clearStateCookie(c *gin.Context) {
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(oidcStateCookieName, "", -1, oidcStateCookiePath, "", pkg.RequestIsHTTPS(c), true)
}

func (h *OIDCHandler) redirectLoginError(c *gin.Context, msg string) {
	c.Redirect(http.StatusFound, "/admin/login?oidc_error="+url.QueryEscape(truncateRunes(msg, 160)))
}

// Status reports whether SSO is enabled so the login page can show the button.
func (h *OIDCHandler) Status(c *gin.Context) {
	st := service.OIDCSettings{}
	if h.svc != nil {
		st = h.svc.Settings()
	}
	name := st.DisplayName
	if strings.TrimSpace(name) == "" {
		name = "企业单点登录"
	}
	pkg.Success(c, OIDCStatusResponse{
		Enabled:     st.Enabled,
		DisplayName: name,
		LoginURL:    "/admin/api/auth/oidc/login",
	})
}

// Login starts the Authorization Code + PKCE flow.
func (h *OIDCHandler) Login(c *gin.Context) {
	st := h.svc.Settings()
	if !st.Enabled {
		pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, "企业单点登录未启用")
		return
	}
	state, err1 := oidcRandomToken(16)
	nonce, err2 := oidcRandomToken(16)
	verifier, err3 := oidcRandomToken(32)
	if err1 != nil || err2 != nil || err3 != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "无法生成登录状态，请稍后重试")
		return
	}
	payload := oidcStatePayload{
		State:     state,
		Nonce:     nonce,
		Verifier:  verifier,
		Redirect:  sanitizeOIDCRedirect(c.Query("redirect")),
		ExpiresAt: time.Now().Add(oidcStateTTL).Unix(),
	}
	signed, err := signOIDCState(payload, h.stateSecret())
	if err != nil {
		if h.logger != nil {
			h.logger.Error("oidc state signing failed", zap.Error(err))
		}
		h.redirectLoginError(c, "单点登录暂不可用：服务端签名密钥未配置")
		return
	}
	authURL, err := h.svc.AuthorizeURL(c.Request.Context(), state, nonce, verifier, h.callbackURL(c))
	if err != nil {
		if h.logger != nil {
			h.logger.Warn("oidc authorize url failed", zap.Error(err))
		}
		h.redirectLoginError(c, "单点登录暂不可用，请检查 OIDC 配置")
		return
	}
	h.setStateCookie(c, signed)
	c.Header("Cache-Control", "no-store")
	c.Redirect(http.StatusFound, authURL)
}

// Callback completes the flow, provisions/maps the admin account and issues
// the same HttpOnly session cookies as the password login.
func (h *OIDCHandler) Callback(c *gin.Context) {
	ctx := c.Request.Context()
	rawCookie, cookieErr := c.Cookie(oidcStateCookieName)
	h.clearStateCookie(c)
	c.Header("Cache-Control", "no-store")
	if cookieErr != nil || rawCookie == "" {
		h.redirectLoginError(c, "单点登录会话已过期，请重新发起登录")
		return
	}
	state, err := parseOIDCState(rawCookie, h.stateSecret())
	if err != nil {
		h.redirectLoginError(c, "单点登录状态无效，请重新发起登录")
		return
	}
	if time.Now().Unix() > state.ExpiresAt {
		h.redirectLoginError(c, "单点登录会话已过期，请重新发起登录")
		return
	}
	if subtle.ConstantTimeCompare([]byte(state.State), []byte(c.Query("state"))) != 1 {
		h.redirectLoginError(c, "单点登录状态校验失败，请重新发起登录")
		return
	}
	if idpErr := strings.TrimSpace(c.Query("error")); idpErr != "" {
		desc := strings.TrimSpace(c.Query("error_description"))
		if desc == "" {
			desc = idpErr
		}
		h.redirectLoginError(c, "身份提供方返回错误："+truncateRunes(desc, 80))
		return
	}
	code := strings.TrimSpace(c.Query("code"))
	if code == "" {
		h.redirectLoginError(c, "单点登录回调缺少授权码")
		return
	}
	ident, err := h.svc.ExchangeAndVerify(ctx, code, state.Verifier, h.callbackURL(c), state.Nonce)
	if err != nil {
		if h.logger != nil {
			h.logger.Warn("oidc callback verify failed", zap.Error(err))
		}
		h.redirectLoginError(c, "单点登录校验失败，请稍后重试或联系管理员")
		return
	}
	res, created, err := h.svc.LoginOrProvision(ctx, ident, c.ClientIP())
	if err != nil {
		if h.logger != nil {
			h.logger.Warn("oidc login failed", zap.String("email", ident.Email), zap.Error(err))
		}
		h.redirectLoginError(c, "单点登录失败："+err.Error())
		return
	}
	if h.sessions != nil && res.SessionID != "" {
		accessClaims, aerr := pkg.ParseToken(res.AccessToken)
		refreshClaims, rerr := pkg.ParseToken(res.RefreshToken)
		if aerr == nil && rerr == nil && refreshClaims.ExpiresAt != nil {
			if rerr := h.sessions.RecordLogin(res.User.ID, res.SessionID, accessClaims.ID, refreshClaims.ID,
				c.ClientIP(), c.GetHeader("User-Agent"), refreshClaims.ExpiresAt.Time); rerr != nil {
				if h.logger != nil {
					h.logger.Error("oidc record session failed", zap.Error(rerr))
				}
				h.redirectLoginError(c, "无法记录登录会话，请稍后重试")
				return
			}
		}
	}
	setAdminSessionCookies(c, res.AccessToken, res.RefreshToken, res.ExpiresIn)
	auditLog(c, h.auditSvc, "auth", "admin_oidc_login", res.User.ID,
		fmt.Sprintf(`{"username":%s,"provisioned":%t}`, strconv.Quote(res.User.Username), created))
	c.Redirect(http.StatusFound, sanitizeOIDCRedirect(state.Redirect))
}
