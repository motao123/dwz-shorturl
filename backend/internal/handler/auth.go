package handler

import (
	"errors"
	"net/http"
	"time"

	"dwz-admin/internal/config"
	"dwz-admin/internal/pkg"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
)

type AuthHandler struct {
	svc service.AuthService
	// rev 是登出的吊销出口（键名与 TTL 只在 service 里定义一次）。
	rev *service.SessionRevocation
}

func NewAuthHandler(svc service.AuthService, rev *service.SessionRevocation) *AuthHandler {
	return &AuthHandler{svc: svc, rev: rev}
}

type LoginRequest struct {
	Username string `json:"username" binding:"required"`
	Password string `json:"password" binding:"required"`
	TotpCode string `json:"totp_code"`
}

type RefreshRequest struct {
	RefreshToken string `json:"refresh_token"`
}

// setAdminSessionCookies puts both tokens in HttpOnly, SameSite=Lax cookies
// scoped to the admin API. The console no longer needs localStorage, so an
// XSS payload cannot read a super_admin token. Secure is set whenever the
// request arrived over TLS (including a trusted reverse proxy's HTTPS).
func setAdminSessionCookies(c *gin.Context, access, refresh string, expiresIn int64) {
	maxAge := int(expiresIn)
	if maxAge <= 0 {
		maxAge = 2 * 60 * 60
	}
	refreshMaxAge := 7 * 24 * 60 * 60
	if cfg := config.Get(); cfg != nil && cfg.JWT.RefreshExpiry > 0 {
		refreshMaxAge = int(cfg.JWT.RefreshExpiry.Seconds())
	}
	secure := pkg.RequestIsHTTPS(c)

	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(pkg.AdminTokenCookie, access, maxAge, pkg.AdminCookiePath, "", secure, true)
	c.SetCookie(pkg.AdminRefreshCookie, refresh, refreshMaxAge, pkg.AdminCookiePath, "", secure, true)
}

// clearAdminSessionCookies mirrors the cookie attributes used when setting
// them; a cookie with mismatched Path would not be overwritten.
func clearAdminSessionCookies(c *gin.Context) {
	secure := pkg.RequestIsHTTPS(c)
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(pkg.AdminTokenCookie, "", -1, pkg.AdminCookiePath, "", secure, true)
	c.SetCookie(pkg.AdminRefreshCookie, "", -1, pkg.AdminCookiePath, "", secure, true)
}

func (h *AuthHandler) Login(c *gin.Context) {
	var req LoginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "请填写用户名和密码")
		return
	}

	result, err := h.svc.Login(req.Username, req.Password, req.TotpCode, c.ClientIP())
	if err != nil {
		// 2FA 账户未提供验证码：返回特殊标记，前端据此展示 TOTP 输入框。
		if errors.Is(err, pkg.ErrTotpRequired) {
			pkg.FailWithData(c, http.StatusUnauthorized, pkg.CodeUnauthorized, "需要两步验证", gin.H{"totp_required": true})
			return
		}
		if errors.Is(err, service.ErrAdmin2FAEnrollmentRequired) {
			pkg.Fail(c, http.StatusForbidden, pkg.CodeForbidden, err.Error())
			return
		}
		pkg.Fail(c, http.StatusUnauthorized, pkg.CodeUnauthorized, err.Error())
		return
	}

	setAdminSessionCookies(c, result.AccessToken, result.RefreshToken, result.ExpiresIn)
	pkg.Success(c, result)
}

func (h *AuthHandler) Refresh(c *gin.Context) {
	var req RefreshRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "请求体不是合法 JSON")
		return
	}

	// The console sends no token in the body: its refresh credential lives in
	// an HttpOnly cookie. Keep the body form for non-browser API clients.
	refreshToken := req.RefreshToken
	if refreshToken == "" {
		if cookie, err := c.Cookie(pkg.AdminRefreshCookie); err == nil {
			refreshToken = cookie
		}
	}
	if refreshToken == "" {
		pkg.Fail(c, http.StatusUnauthorized, pkg.CodeUnauthorized, "refresh_token 不能为空")
		return
	}

	result, err := h.svc.Refresh(refreshToken)
	if err != nil {
		pkg.Fail(c, http.StatusUnauthorized, pkg.CodeUnauthorized, err.Error())
		return
	}

	setAdminSessionCookies(c, result.AccessToken, result.RefreshToken, result.ExpiresIn)
	pkg.Success(c, result)
}

func (h *AuthHandler) Logout(c *gin.Context) {
	// P1-4: revoke the current access token by blacklisting its jti until it
	// would naturally expire. The Auth middleware rejects revoked jtis.
	if h.rev != nil {
		jti := c.GetString("token_jti")
		if exp, ok := c.Get("token_exp"); ok && jti != "" {
			if t, ok2 := exp.(time.Time); ok2 {
				_ = h.rev.BlacklistToken(c.Request.Context(), jti, t)
			}
		}
	}

	// #7: also revoke the refresh token. Blacklisting only the access jti left a
	// logged-out session able to mint a brand-new access token from the refresh
	// token for up to refresh_expiry (7 days by default) — "log out" did not log
	// the session out.
	if h.rev != nil {
		rt := c.Query("refresh_token")
		if rt == "" {
			if cookie, err := c.Cookie(pkg.AdminRefreshCookie); err == nil {
				rt = cookie
			}
		}
		if rt != "" {
			if jti, ttl, err := pkg.RefreshTokenIdentity(rt); err == nil && jti != "" && ttl > 0 {
				_ = h.rev.BlacklistToken(c.Request.Context(), jti, time.Now().Add(ttl))
			}
		}
	}
	clearAdminSessionCookies(c)
	pkg.Success(c, nil)
}

func (h *AuthHandler) GetMe(c *gin.Context) {
	userID := c.GetUint64("user_id")

	info, err := h.svc.GetMe(userID)
	if err != nil {
		pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, "user not found")
		return
	}

	pkg.Success(c, info)
}
