package handler

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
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

// SAML 2.0 SSO admin login endpoints (v1.21). Mirrors the stateless OIDC design:
// the AuthnRequest ID, RelayState and post-login redirect are sealed in an
// HMAC-signed HttpOnly cookie scoped to the SAML endpoints and valid for 10
// minutes, so no server-side session table is needed across replicas.

const (
	samlStateCookieName = "dwz_saml_state"
	samlStateCookiePath = "/admin/api/auth/saml"
	samlStateTTL        = 10 * time.Minute
)

type samlStatePayload struct {
	RequestID string `json:"q"`
	Relay     string `json:"r"`
	Redirect  string `json:"d"`
	ExpiresAt int64  `json:"e"`
}

// signSAMLState encodes base64url(json)+"."+base64url(HMAC-SHA256(secret, body)).
func signSAMLState(p samlStatePayload, secret string) (string, error) {
	if strings.TrimSpace(secret) == "" {
		return "", fmt.Errorf("SAML state signing secret is not configured")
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

func parseSAMLState(token, secret string) (*samlStatePayload, error) {
	if strings.TrimSpace(secret) == "" {
		return nil, fmt.Errorf("SAML state signing secret is not configured")
	}
	parts := strings.SplitN(token, ".", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return nil, fmt.Errorf("malformed SAML state cookie")
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, fmt.Errorf("malformed SAML state signature")
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(parts[0]))
	if !hmac.Equal(sig, mac.Sum(nil)) {
		return nil, fmt.Errorf("SAML state signature mismatch")
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, fmt.Errorf("malformed SAML state payload")
	}
	var p samlStatePayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, fmt.Errorf("malformed SAML state json")
	}
	if p.RequestID == "" || p.Relay == "" {
		return nil, fmt.Errorf("incomplete SAML state payload")
	}
	return &p, nil
}

// SAMLStatusResponse is returned by GET /admin/api/auth/saml/status.
type SAMLStatusResponse struct {
	Enabled     bool   `json:"enabled"`
	DisplayName string `json:"display_name"`
	LoginURL    string `json:"login_url"`
}

// SAMLHandler serves the public SAML login endpoints.
type SAMLHandler struct {
	svc      service.SAMLService
	sessions AdminSessionStore
	auditSvc service.AuditService
	logger   *zap.Logger
	baseURL  func() string
	secretFn func() string
}

func NewSAMLHandler(svc service.SAMLService, sessions AdminSessionStore, auditSvc service.AuditService) *SAMLHandler {
	return &SAMLHandler{svc: svc, sessions: sessions, auditSvc: auditSvc}
}

func (h *SAMLHandler) WithBaseURL(fn func() string) *SAMLHandler {
	h.baseURL = fn
	return h
}

func (h *SAMLHandler) WithLogger(l *zap.Logger) *SAMLHandler {
	h.logger = l
	return h
}

func (h *SAMLHandler) WithStateSecret(fn func() string) *SAMLHandler {
	h.secretFn = fn
	return h
}

func (h *SAMLHandler) stateSecret() string {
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

// requestBaseURL resolves the public origin used to build SP metadata / ACS
// URLs: configured public.base_url wins, otherwise the request scheme + host.
func (h *SAMLHandler) requestBaseURL(c *gin.Context) string {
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
	return strings.TrimRight(base, "/")
}

// stateCookieSameSite returns None on HTTPS so the cookie survives the IdP's
// cross-site POST-back to /acs (Lax cookies are not sent on cross-site POST
// navigations, which would break every real-world SAML IdP). Plain-HTTP local
// setups keep Lax because None requires Secure.
func (h *SAMLHandler) stateCookieSameSite(c *gin.Context) http.SameSite {
	if pkg.RequestIsHTTPS(c) {
		return http.SameSiteNoneMode
	}
	return http.SameSiteLaxMode
}

func (h *SAMLHandler) setStateCookie(c *gin.Context, value string) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     samlStateCookieName,
		Value:    value,
		MaxAge:   int(samlStateTTL.Seconds()),
		Path:     samlStateCookiePath,
		Secure:   pkg.RequestIsHTTPS(c),
		HttpOnly: true,
		SameSite: h.stateCookieSameSite(c),
	})
}

func (h *SAMLHandler) clearStateCookie(c *gin.Context) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     samlStateCookieName,
		Value:    "",
		MaxAge:   -1,
		Path:     samlStateCookiePath,
		Secure:   pkg.RequestIsHTTPS(c),
		HttpOnly: true,
		SameSite: h.stateCookieSameSite(c),
	})
}

func (h *SAMLHandler) redirectLoginError(c *gin.Context, msg string) {
	c.Redirect(http.StatusFound, "/admin/login?sso_error="+url.QueryEscape(truncateRunes(msg, 160)))
}

func (h *SAMLHandler) settings() service.SAMLSettings {
	if h.svc == nil {
		return service.SAMLSettings{}
	}
	return h.svc.Settings()
}

// Status reports whether SAML SSO is enabled so the login page can show the button.
func (h *SAMLHandler) Status(c *gin.Context) {
	st := h.settings()
	name := st.DisplayName
	if strings.TrimSpace(name) == "" {
		name = "企业单点登录 (SAML)"
	}
	pkg.Success(c, SAMLStatusResponse{
		Enabled:     st.Enabled,
		DisplayName: name,
		LoginURL:    "/admin/api/auth/saml/login",
	})
}

// Metadata serves this SP's EntityDescriptor XML (public: an administrator
// copies it into the IdP before enabling SAML, so it must work while disabled).
func (h *SAMLHandler) Metadata(c *gin.Context) {
	if h.svc == nil {
		pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, "SAML 未配置")
		return
	}
	xmlData, err := h.svc.Metadata(c.Request.Context(), h.requestBaseURL(c))
	if err != nil {
		if h.logger != nil {
			h.logger.Warn("saml metadata generation failed", zap.Error(err))
		}
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "生成 SAML SP 元数据失败")
		return
	}
	c.Header("Cache-Control", "no-store")
	c.Data(http.StatusOK, "application/samlmetadata+xml; charset=utf-8", xmlData)
}

// Login starts the SAML Web Browser SSO flow via HTTP-Redirect binding.
func (h *SAMLHandler) Login(c *gin.Context) {
	if h.svc == nil || !h.settings().Enabled {
		pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, "SAML 单点登录未启用")
		return
	}
	relay, err := oidcRandomToken(18)
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "无法生成登录状态，请稍后重试")
		return
	}
	redirect := sanitizeOIDCRedirect(c.Query("redirect"))
	req, err := h.svc.BuildAuthRequest(c.Request.Context(), h.requestBaseURL(c), relay)
	if err != nil {
		if h.logger != nil {
			h.logger.Warn("saml authorize request failed", zap.Error(err))
		}
		h.redirectLoginError(c, "SAML 单点登录暂不可用，请检查 IdP 元数据与站点访问地址")
		return
	}
	signed, err := signSAMLState(samlStatePayload{
		RequestID: req.RequestID,
		Relay:     relay,
		Redirect:  redirect,
		ExpiresAt: time.Now().Add(samlStateTTL).Unix(),
	}, h.stateSecret())
	if err != nil {
		if h.logger != nil {
			h.logger.Error("saml state signing failed", zap.Error(err))
		}
		h.redirectLoginError(c, "单点登录暂不可用：服务端签名密钥未配置")
		return
	}
	h.setStateCookie(c, signed)
	c.Header("Cache-Control", "no-store")
	if req.RedirectURL != "" {
		c.Redirect(http.StatusFound, req.RedirectURL)
		return
	}
	if req.PostFormURL == "" || req.SAMLRequest == "" {
		h.redirectLoginError(c, "SAML 单点登录暂不可用：IdP 未返回可用的单点登录端点")
		return
	}
	if err := h.renderPostForm(c, req); err != nil {
		if h.logger != nil {
			h.logger.Error("saml post form render failed", zap.Error(err))
		}
		h.redirectLoginError(c, "SAML 单点登录暂不可用，请稍后重试")
	}
}

// samlPostFormOrigin extracts scheme://host from the IdP SSO URL for the CSP
// form-action allowlist. Returns "" when the URL is not a valid http(s) URL.
func samlPostFormOrigin(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

func samlPostFormNonce() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(buf), nil
}

// buildSAMLPostFormPage renders the HTTP-POST binding auto-submit page. Every
// value is HTML-escaped; the only script is the submit call, authorised by the
// per-response CSP nonce (the admin console's strict CSP forbids inline script).
func buildSAMLPostFormPage(postURL, samlRequest, relayState, nonce string) string {
	return `<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="robots" content="noindex, nofollow">
<title>正在跳转到企业登录…</title>
</head>
<body>
<form id="saml-post-form" method="post" action="` + html.EscapeString(postURL) + `">
<input type="hidden" name="SAMLRequest" value="` + html.EscapeString(samlRequest) + `">
<input type="hidden" name="RelayState" value="` + html.EscapeString(relayState) + `">
<noscript><button type="submit">继续登录</button></noscript>
</form>
<script nonce="` + html.EscapeString(nonce) + `">document.getElementById('saml-post-form').submit();</script>
</body>
</html>
`
}

// renderPostForm serves the HTTP-POST binding AuthnRequest page.
func (h *SAMLHandler) renderPostForm(c *gin.Context, req *service.SAMLAuthRequest) error {
	origin := samlPostFormOrigin(req.PostFormURL)
	if origin == "" {
		return fmt.Errorf("invalid SAML POST endpoint")
	}
	nonce, err := samlPostFormNonce()
	if err != nil {
		return err
	}
	page := buildSAMLPostFormPage(req.PostFormURL, req.SAMLRequest, req.RelayState, nonce)
	c.Header("Content-Security-Policy",
		"default-src 'none'; script-src 'nonce-"+nonce+"'; form-action "+origin+"; base-uri 'none'; frame-ancestors 'none'")
	c.Header("Referrer-Policy", "no-referrer")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(page))
	return nil
}

// ACS is the Assertion Consumer Service: validates the POST-back response, maps
// or provisions the admin account and issues the same session cookies as the
// password / OIDC login.
func (h *SAMLHandler) ACS(c *gin.Context) {
	ctx := c.Request.Context()
	c.Header("Cache-Control", "no-store")
	if h.svc == nil || !h.settings().Enabled {
		h.redirectLoginError(c, "SAML 单点登录未启用")
		return
	}
	if err := c.Request.ParseForm(); err != nil {
		h.redirectLoginError(c, "SAML 回调表单无效")
		return
	}
	rawCookie, cookieErr := c.Cookie(samlStateCookieName)
	h.clearStateCookie(c)
	if cookieErr != nil || rawCookie == "" {
		h.redirectLoginError(c, "SAML 登录会话已过期，请重新发起登录")
		return
	}
	state, err := parseSAMLState(rawCookie, h.stateSecret())
	if err != nil {
		h.redirectLoginError(c, "SAML 登录状态无效，请重新发起登录")
		return
	}
	if time.Now().Unix() > state.ExpiresAt {
		h.redirectLoginError(c, "SAML 登录会话已过期，请重新发起登录")
		return
	}
	relay := strings.TrimSpace(c.PostForm("RelayState"))
	if subtle.ConstantTimeCompare([]byte(state.Relay), []byte(relay)) != 1 {
		h.redirectLoginError(c, "SAML 登录状态校验失败，请重新发起登录")
		return
	}
	if strings.TrimSpace(c.PostForm("SAMLResponse")) == "" {
		h.redirectLoginError(c, "SAML 回调缺少断言响应")
		return
	}
	ident, err := h.svc.ParseResponse(ctx, h.requestBaseURL(c), c.Request, []string{state.RequestID})
	if err != nil {
		if h.logger != nil {
			h.logger.Warn("saml response verify failed", zap.Error(err))
		}
		h.redirectLoginError(c, "SAML 断言校验失败，请稍后重试或联系管理员")
		return
	}
	res, created, err := h.svc.LoginOrProvision(ctx, ident, c.ClientIP())
	if err != nil {
		if h.logger != nil {
			h.logger.Warn("saml login failed", zap.String("email", ident.Email), zap.Error(err))
		}
		h.redirectLoginError(c, "SAML 单点登录失败："+err.Error())
		return
	}
	if h.sessions != nil && res.SessionID != "" {
		accessClaims, aerr := pkg.ParseToken(res.AccessToken)
		refreshClaims, rerr := pkg.ParseToken(res.RefreshToken)
		if aerr == nil && rerr == nil && refreshClaims.ExpiresAt != nil {
			if rerr := h.sessions.RecordLogin(res.User.ID, res.SessionID, accessClaims.ID, refreshClaims.ID,
				c.ClientIP(), c.GetHeader("User-Agent"), refreshClaims.ExpiresAt.Time); rerr != nil {
				if h.logger != nil {
					h.logger.Error("saml record session failed", zap.Error(rerr))
				}
				h.redirectLoginError(c, "无法记录登录会话，请稍后重试")
				return
			}
		}
	}
	setAdminSessionCookies(c, res.AccessToken, res.RefreshToken, res.ExpiresIn)
	auditLog(c, h.auditSvc, "auth", "admin_saml_login", res.User.ID,
		fmt.Sprintf(`{"username":%s,"provisioned":%t}`, strconv.Quote(res.User.Username), created))
	c.Redirect(http.StatusFound, sanitizeOIDCRedirect(state.Redirect))
}
