package handler

import (
	"errors"
	"net/http"
	"strconv"

	"dwz-admin/internal/pkg"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
)

// MemberSecurityHandler exposes member 2FA (TOTP + recovery codes) and login
// device/session management. Member routes are authenticated by MemberAuth;
// admin routes require the members.read / members.update permissions.
type MemberSecurityHandler struct {
	svc      service.MemberSecurityService
	auditSvc service.AuditService
}

func NewMemberSecurityHandler(svc service.MemberSecurityService, auditSvc service.AuditService) *MemberSecurityHandler {
	return &MemberSecurityHandler{svc: svc, auditSvc: auditSvc}
}

type TotpCodeRequest struct {
	Password     string `json:"password"`
	Code         string `json:"code"`
	RecoveryCode string `json:"recovery_code"`
}

type MemberEnableTotpRequest struct {
	Password string `json:"password"`
	Code     string `json:"code"`
	Secret   string `json:"secret"`
}

func failMemberSecurity(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrMemberNotFound):
		pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, "member not found")
	case errors.Is(err, service.ErrMemberSessionNotFound):
		pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, err.Error())
	case errors.Is(err, service.ErrMemberPasswordWrong),
		errors.Is(err, service.ErrMemberTotpInvalid),
		errors.Is(err, service.ErrMemberSecondFactorRequired),
		errors.Is(err, service.ErrMemberTotpAlreadyEnabled),
		errors.Is(err, service.ErrMemberTotpNotEnabled):
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, err.Error())
	case errors.Is(err, service.ErrMemberTotpConfigMissing):
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, err.Error())
	default:
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "操作失败，请稍后重试")
	}
}

func (h *MemberSecurityHandler) TotpStatus(c *gin.Context) {
	memberID := c.GetUint64("member_id")
	st, err := h.svc.TotpStatus(memberID)
	if err != nil {
		failMemberSecurity(c, err)
		return
	}
	pkg.Success(c, st)
}

func (h *MemberSecurityHandler) ProvisionTotp(c *gin.Context) {
	memberID := c.GetUint64("member_id")
	secret, uri, err := h.svc.ProvisionTotp(memberID)
	if err != nil {
		failMemberSecurity(c, err)
		return
	}
	pkg.Success(c, gin.H{"secret": secret, "uri": uri})
}

func (h *MemberSecurityHandler) EnableTotp(c *gin.Context) {
	memberID := c.GetUint64("member_id")
	var req MemberEnableTotpRequest
	if err := c.ShouldBindJSON(&req); err != nil || req.Password == "" || req.Code == "" || req.Secret == "" {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "请填写当前密码、密钥与 6 位验证码")
		return
	}
	codes, err := h.svc.EnableTotp(memberID, req.Password, req.Code, req.Secret)
	if err != nil {
		failMemberSecurity(c, err)
		return
	}
	pkg.Success(c, gin.H{"recovery_codes": codes})
}

func (h *MemberSecurityHandler) DisableTotp(c *gin.Context) {
	memberID := c.GetUint64("member_id")
	var req TotpCodeRequest
	if err := c.ShouldBindJSON(&req); err != nil || req.Password == "" {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "请输入当前密码")
		return
	}
	if err := h.svc.DisableTotp(memberID, req.Password, req.Code, req.RecoveryCode); err != nil {
		failMemberSecurity(c, err)
		return
	}
	pkg.Success(c, gin.H{"enabled": false})
}

func (h *MemberSecurityHandler) RegenerateRecoveryCodes(c *gin.Context) {
	memberID := c.GetUint64("member_id")
	var req TotpCodeRequest
	if err := c.ShouldBindJSON(&req); err != nil || req.Password == "" {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "请输入当前密码")
		return
	}
	codes, err := h.svc.RegenerateRecoveryCodes(memberID, req.Password, req.Code, req.RecoveryCode)
	if err != nil {
		failMemberSecurity(c, err)
		return
	}
	pkg.Success(c, gin.H{"recovery_codes": codes})
}

func (h *MemberSecurityHandler) ListSessions(c *gin.Context) {
	memberID := c.GetUint64("member_id")
	current := c.GetString("member_session_id")
	list, err := h.svc.ListSessions(memberID, current)
	if err != nil {
		failMemberSecurity(c, err)
		return
	}
	pkg.Success(c, gin.H{"sessions": list})
}

func (h *MemberSecurityHandler) RevokeSession(c *gin.Context) {
	memberID := c.GetUint64("member_id")
	sid, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid session id")
		return
	}
	if err := h.svc.RevokeSession(memberID, sid); err != nil {
		failMemberSecurity(c, err)
		return
	}
	pkg.Success(c, gin.H{"revoked": true})
}

func (h *MemberSecurityHandler) RevokeOtherSessions(c *gin.Context) {
	memberID := c.GetUint64("member_id")
	current := c.GetString("member_session_id")
	n, err := h.svc.RevokeOtherSessions(memberID, current)
	if err != nil {
		failMemberSecurity(c, err)
		return
	}
	pkg.Success(c, gin.H{"revoked": n})
}

// --- Admin endpoints -------------------------------------------------------

func (h *MemberSecurityHandler) AdminListSessions(c *gin.Context) {
	memberID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid member id")
		return
	}
	list, err := h.svc.AdminListSessions(memberID)
	if err != nil {
		failMemberSecurity(c, err)
		return
	}
	pkg.Success(c, gin.H{"sessions": list})
}

func (h *MemberSecurityHandler) AdminRevokeSession(c *gin.Context) {
	memberID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid member id")
		return
	}
	sid, err := strconv.ParseUint(c.Param("sid"), 10, 64)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid session id")
		return
	}
	if err := h.svc.AdminRevokeSession(memberID, sid); err != nil {
		failMemberSecurity(c, err)
		return
	}
	h.audit(c, "member_session_revoke", memberID, `{"session_id":`+strconv.FormatUint(sid, 10)+`}`)
	pkg.Success(c, gin.H{"revoked": true})
}

func (h *MemberSecurityHandler) AdminRevokeAllSessions(c *gin.Context) {
	memberID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid member id")
		return
	}
	if err := h.svc.AdminRevokeAllSessions(memberID); err != nil {
		failMemberSecurity(c, err)
		return
	}
	h.audit(c, "member_sessions_revoke", memberID, `{"action":"all"}`)
	pkg.Success(c, gin.H{"revoked": true})
}

func (h *MemberSecurityHandler) AdminResetTotp(c *gin.Context) {
	memberID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid member id")
		return
	}
	if err := h.svc.AdminResetTotp(memberID); err != nil {
		failMemberSecurity(c, err)
		return
	}
	h.audit(c, "member_totp_reset", memberID, `{"action":"reset"}`)
	pkg.Success(c, gin.H{"enabled": false})
}

func (h *MemberSecurityHandler) audit(c *gin.Context, action string, resourceID uint64, detail string) {
	if h.auditSvc == nil {
		return
	}
	uid := c.GetUint64("user_id")
	_ = h.auditSvc.Log(&uid, action, "member", strconv.FormatUint(resourceID, 10), detail, c.ClientIP(), c.GetHeader("User-Agent"))
}
