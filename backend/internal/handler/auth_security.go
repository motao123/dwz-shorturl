package handler

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"dwz-admin/internal/pkg"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
)

// AdminTotpProvider is the slice of *service.UserService needed for
// administrator self-service 2FA and high-risk step-up verification.
type AdminTotpProvider interface {
	TotpStatus(id uint64) (bool, error)
	ProvisionTotp(id uint64) (string, string, error)
	EnableTotp(id uint64, code, secret string) error
	DisableTotp(id uint64) error
	VerifyTotp(id uint64, code string) error
}

// AdminSessionManager is the slice of service.AdminSessionService the auth
// handler uses for the signed-in administrator's own devices.
type AdminSessionManager interface {
	RecordLogin(userID uint64, sid, accessJTI, refreshJTI, ip, userAgent string, expiresAt time.Time) error
	RecordRefresh(sid, accessJTI, refreshJTI string, expiresAt time.Time) error
	ListOwn(userID uint64, currentSID string) ([]service.AdminSessionView, error)
	RevokeOwn(userID, sessionRowID uint64, currentSID string) error
	RevokeOwnOthers(userID uint64, currentSID string) (int64, error)
	RevokeBySession(sid, reason string) error
}

// AdminSessionStore is the full session service used by both the account menu
// (own devices) and user management (other administrators).
type AdminSessionStore interface {
	AdminSessionManager
	AdminList(userID uint64) ([]service.AdminSessionView, error)
	AdminRevoke(userID, sessionRowID, actorID uint64) error
	AdminRevokeAll(userID, actorID uint64) (int64, error)
	RevokeAllForUser(userID uint64, reason string) (int64, error)
}

const (
	// adminStepUpTTL is how long a successful TOTP re-verification stays valid
	// for subsequent high-risk requests from the same browser tab session.
	adminStepUpTTL = 10 * time.Minute
	// adminStepUpMaxAttempts bounds verification attempts per administrator.
	adminStepUpMaxAttempts = 10
	adminStepUpWindow      = 5 * time.Minute
)

func isSixDigitCode(code string) bool {
	if len(code) != 6 {
		return false
	}
	for i := 0; i < len(code); i++ {
		if code[i] < '0' || code[i] > '9' {
			return false
		}
	}
	return true
}

func failAdminSession(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrAdminSessionNotFound):
		pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, err.Error())
	case errors.Is(err, service.ErrAdminSessionCurrent):
		pkg.Fail(c, http.StatusUnprocessableEntity, pkg.CodeValidation, err.Error())
	default:
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "操作失败，请稍后重试")
	}
}

type StepUpRequest struct {
	Code string `json:"code"`
}

// StepUp exchanges a fresh TOTP code for a short-lived step-up token. The
// token is bound to the caller and accepted only by sensitive admin routes
// while the "security.admin_step_up" policy is enabled.
func (h *AuthHandler) StepUp(c *gin.Context) {
	var req StepUpRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "请输入 6 位动态验证码")
		return
	}
	code := strings.TrimSpace(req.Code)
	if !isSixDigitCode(code) {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "请输入 6 位数字动态验证码")
		return
	}
	if h.totp == nil {
		pkg.Fail(c, http.StatusServiceUnavailable, pkg.CodeInternalError, "两步验证服务暂不可用，请稍后重试")
		return
	}
	uid := c.GetUint64("user_id")
	if uid == 0 {
		pkg.Fail(c, http.StatusUnauthorized, pkg.CodeUnauthorized, "请先登录")
		return
	}
	if h.limiter != nil {
		ok, err := h.limiter.Allow(c.Request.Context(), "admin-stepup:"+strconv.FormatUint(uid, 10),
			adminStepUpMaxAttempts, adminStepUpWindow)
		if err != nil {
			pkg.Fail(c, http.StatusServiceUnavailable, pkg.CodeInternalError, "限流服务暂不可用，请稍后再试")
			return
		}
		if !ok {
			pkg.Fail(c, http.StatusTooManyRequests, pkg.CodeRateLimit, "验证尝试过于频繁，请稍后再试")
			return
		}
	}
	if err := h.totp.VerifyTotp(uid, code); err != nil {
		switch {
		case errors.Is(err, service.ErrTotpNotBound):
			pkg.Fail(c, http.StatusUnprocessableEntity, pkg.CodeValidation,
				"当前账号尚未绑定动态口令，请先在「账号安全」中开启两步验证")
		case errors.Is(err, service.ErrTotpInvalid):
			pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "动态验证码不正确，请检查手机时间后重试")
		default:
			pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "验证失败，请稍后重试")
		}
		return
	}
	token, expiresAt, err := pkg.GenerateStepUpToken(uid, adminStepUpTTL)
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "生成验证凭据失败，请稍后重试")
		return
	}
	auditLog(c, h.auditSvc, "auth", "auth_step_up", uid, "")
	pkg.Success(c, gin.H{
		"step_up_token": token,
		"expires_in":    int64(adminStepUpTTL / time.Second),
		"expires_at":    expiresAt,
	})
}

// TotpStatus reports whether the signed-in administrator has TOTP bound.
func (h *AuthHandler) TotpStatus(c *gin.Context) {
	if h.totp == nil {
		pkg.Fail(c, http.StatusServiceUnavailable, pkg.CodeInternalError, "两步验证服务暂不可用，请稍后重试")
		return
	}
	enabled, err := h.totp.TotpStatus(c.GetUint64("user_id"))
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "加载两步验证状态失败")
		return
	}
	pkg.Success(c, gin.H{"enabled": enabled})
}

// ProvisionTotp generates a fresh TOTP secret for self enrollment (not yet
// persisted until EnableTotp validates a code).
func (h *AuthHandler) ProvisionTotp(c *gin.Context) {
	if h.totp == nil {
		pkg.Fail(c, http.StatusServiceUnavailable, pkg.CodeInternalError, "两步验证服务暂不可用，请稍后重试")
		return
	}
	uid := c.GetUint64("user_id")
	enabled, err := h.totp.TotpStatus(uid)
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "加载两步验证状态失败")
		return
	}
	if enabled {
		pkg.Fail(c, http.StatusUnprocessableEntity, pkg.CodeValidation, "已开启两步验证，如需更换请先关闭后再重新绑定")
		return
	}
	secret, uri, err := h.totp.ProvisionTotp(uid)
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "生成两步验证密钥失败")
		return
	}
	pkg.Success(c, gin.H{"secret": secret, "uri": uri})
}

type SelfEnableTotpRequest struct {
	Code   string `json:"code" binding:"required"`
	Secret string `json:"secret" binding:"required"`
}

// EnableTotp validates a TOTP code against a provisioned secret and binds it
// to the signed-in account.
func (h *AuthHandler) EnableTotp(c *gin.Context) {
	if h.totp == nil {
		pkg.Fail(c, http.StatusServiceUnavailable, pkg.CodeInternalError, "两步验证服务暂不可用，请稍后重试")
		return
	}
	var req SelfEnableTotpRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "请输入 6 位动态验证码")
		return
	}
	code := strings.TrimSpace(req.Code)
	secret := strings.TrimSpace(req.Secret)
	if !isSixDigitCode(code) || secret == "" {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "请输入 6 位动态验证码并重新扫码获取密钥")
		return
	}
	uid := c.GetUint64("user_id")
	enabled, err := h.totp.TotpStatus(uid)
	if err == nil && enabled {
		pkg.Fail(c, http.StatusUnprocessableEntity, pkg.CodeValidation, "已开启两步验证，如需更换请先关闭后再重新绑定")
		return
	}
	if err := h.totp.EnableTotp(uid, code, secret); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, err.Error())
		return
	}
	auditLog(c, h.auditSvc, "auth", "admin_totp_enable", uid, "")
	pkg.Success(c, gin.H{"enabled": true})
}

type SelfDisableTotpRequest struct {
	Code string `json:"code"`
}

// DisableTotp turns off self-service 2FA after verifying a current code. It is
// refused while either security policy (mandatory sign-in 2FA or high-risk
// step-up) is enabled, because disabling would lock the operator out.
func (h *AuthHandler) DisableTotp(c *gin.Context) {
	if h.totp == nil {
		pkg.Fail(c, http.StatusServiceUnavailable, pkg.CodeInternalError, "两步验证服务暂不可用，请稍后重试")
		return
	}
	if (h.require2FA != nil && h.require2FA()) || (h.stepUpEnabled != nil && h.stepUpEnabled()) {
		pkg.Fail(c, http.StatusUnprocessableEntity, pkg.CodeValidation,
			"已开启安全策略（强制两步验证或高风险操作二次验证），暂不可关闭动态口令；如需关闭请先关闭对应策略")
		return
	}
	var req SelfDisableTotpRequest
	_ = c.ShouldBindJSON(&req)
	code := strings.TrimSpace(req.Code)
	if !isSixDigitCode(code) {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "请输入 6 位动态验证码后再关闭")
		return
	}
	uid := c.GetUint64("user_id")
	if err := h.totp.VerifyTotp(uid, code); err != nil {
		switch {
		case errors.Is(err, service.ErrTotpNotBound):
			pkg.Fail(c, http.StatusUnprocessableEntity, pkg.CodeValidation, "当前账号尚未开启两步验证")
		case errors.Is(err, service.ErrTotpInvalid):
			pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "动态验证码不正确，请重试")
		default:
			pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "验证失败，请稍后重试")
		}
		return
	}
	if err := h.totp.DisableTotp(uid); err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "关闭两步验证失败，请稍后重试")
		return
	}
	auditLog(c, h.auditSvc, "auth", "admin_totp_disable", uid, "")
	pkg.Success(c, gin.H{"enabled": false})
}

// ListSessions returns the caller's active login devices.
func (h *AuthHandler) ListSessions(c *gin.Context) {
	if h.sessions == nil {
		pkg.Success(c, gin.H{"sessions": []service.AdminSessionView{}})
		return
	}
	list, err := h.sessions.ListOwn(c.GetUint64("user_id"), c.GetString("session_id"))
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "加载登录设备失败")
		return
	}
	pkg.Success(c, gin.H{"sessions": list})
}

// RevokeSession signs out one of the caller's other devices.
func (h *AuthHandler) RevokeSession(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "无效的会话编号")
		return
	}
	if h.sessions == nil {
		pkg.Fail(c, http.StatusServiceUnavailable, pkg.CodeInternalError, "登录设备管理暂不可用")
		return
	}
	uid := c.GetUint64("user_id")
	if err := h.sessions.RevokeOwn(uid, id, c.GetString("session_id")); err != nil {
		failAdminSession(c, err)
		return
	}
	auditLog(c, h.auditSvc, "auth", "admin_session_revoke", id, fmt.Sprintf(`{"session_id":%d}`, id))
	pkg.Success(c, nil)
}

// RevokeOtherSessions signs out every other device of the caller.
func (h *AuthHandler) RevokeOtherSessions(c *gin.Context) {
	if h.sessions == nil {
		pkg.Fail(c, http.StatusServiceUnavailable, pkg.CodeInternalError, "登录设备管理暂不可用")
		return
	}
	uid := c.GetUint64("user_id")
	n, err := h.sessions.RevokeOwnOthers(uid, c.GetString("session_id"))
	if err != nil {
		failAdminSession(c, err)
		return
	}
	auditLog(c, h.auditSvc, "auth", "admin_sessions_revoke_others", uid, fmt.Sprintf(`{"revoked":%d}`, n))
	pkg.Success(c, gin.H{"revoked": n})
}
