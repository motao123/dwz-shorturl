package handler

import (
	"errors"
	"net/http"
	"strings"

	"dwz-admin/internal/model"
	"dwz-admin/internal/pkg"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// v1.34 password recovery by SMS.
//
// Two actions on /member.php use the same memberRespond envelope as the rest
// of the legacy member front:
//
//   - send_reset_sms_code: text a 6-digit reset code to a phone number that is
//     registered / bound to a member account.
//   - reset_password_sms: verify that code, set a new password, and invalidate
//     every existing login session of the account.
//
// Anti-enumeration contract: send_reset_sms_code answers unknown and known
// phone numbers with the exact same 200 envelope. Unknown numbers never reach
// the SMS gateway and never reserve that phone's cooldown / daily quota; only
// the IP bucket is charged for both. Neither action is gated on
// registration_enabled / registration_mode, so a member can still recover a
// password after public sign-up has been closed. reset_password_sms never
// reveals whether the phone exists and never signs the caller in.
const (
	resetSMSDefaultCooldown = 60
	resetSMSDefaultTTL      = 300

	// Per-IP fixed-window budgets for the two reset actions.
	resetSMSSendIPLimit  = 10
	resetSMSSendIPWindow = 600
	resetSMSPwIPLimit    = 20
	resetSMSPwIPWindow   = 600

	// resetSMSBadCodeMessage is deliberately identical for an unknown phone, a
	// wrong code, an expired code and an already-consumed code.
	resetSMSBadCodeMessage = "验证码不正确或已过期，请重新获取"
	// resetSMSUnavailableMessage is shown when the SMS gateway is not configured.
	resetSMSUnavailableMessage = "短信服务尚未配置，请联系管理员"
	// resetSMSRateLimitedMessage is shown when the IP bucket or a per-phone SMS
	// budget (cooldown / daily limit / global daily budget) is exhausted.
	resetSMSRateLimitedMessage = "请求过于频繁，请稍后再试"
	// resetSMSFailedMessage masks internal failures (DB / hashing) from clients.
	resetSMSFailedMessage = "重置失败，请稍后重试"
)

// legacyValidateResetPassword applies the same password policy as registration
// and change_password: 8-64 characters containing both a letter and a digit.
func legacyValidateResetPassword(password string) (msg string, code int, ok bool) {
	if len(password) < 8 || len(password) > 64 || !legacyPasswordHasLetterAndDigit(password) {
		return "密码需 8-64 位且同时包含字母和数字", 10021, false
	}
	return "", 0, true
}

// handleSendResetSMSCode implements action=send_reset_sms_code.
func (h *LegacyFrontHandler) handleSendResetSMSCode(c *gin.Context, ip string) {
	// The IP bucket is charged before anything else, including for unknown
	// phone numbers, so the endpoint cannot be used to spray reset SMS.
	if !h.rateLimitFailOpen(c, "member.reset_sms:"+ip, resetSMSSendIPLimit, resetSMSSendIPWindow, 1) {
		memberRespond(c, http.StatusTooManyRequests, 0, resetSMSRateLimitedMessage, 10005, nil)
		return
	}
	phone := service.NormalizePhone(legacyPostString(c, "phone"))
	if phone == "" || !service.ValidChinaMobile(phone) {
		memberRespond(c, http.StatusBadRequest, 0, "请输入正确的 11 位手机号", codePhoneInvalid, nil)
		return
	}
	smsCfg := h.runtimeCfg.SMSConfig()
	if h.sms == nil || !smsCfg.Configured() {
		memberRespond(c, http.StatusUnprocessableEntity, 0, resetSMSUnavailableMessage, codeSMSNotConfigured, nil)
		return
	}
	cooldown := smsCfg.SendInterval
	if cooldown <= 0 {
		cooldown = resetSMSDefaultCooldown
	}
	ttl := smsCfg.CodeTTL
	if ttl <= 0 {
		ttl = resetSMSDefaultTTL
	}
	success := func(cooldownSeconds int) {
		memberRespond(c, http.StatusOK, 1, "验证码已发送，请注意查收", 1, map[string]interface{}{
			"cooldown": cooldownSeconds,
			"ttl":      ttl,
		})
	}

	// Registration switches are intentionally not consulted here: password
	// recovery must keep working when sign-up is closed or email-only.
	//
	// Anti-enumeration: an unknown phone gets the same success answer without
	// touching the gateway, the per-phone cooldown or the daily counter.
	if h.findMemberByPhone(phone) == nil {
		success(cooldown)
		return
	}

	sentCooldown, err := h.sms.SendResetCode(c.Request.Context(), phone)
	if err != nil {
		var cd *service.SMSCooldownError
		switch {
		case errors.As(err, &cd):
			memberRespond(c, http.StatusTooManyRequests, 0, err.Error(), 10005, nil)
		case errors.Is(err, service.ErrSMSDailyLimit), errors.Is(err, service.ErrSMSGlobalBudget):
			memberRespond(c, http.StatusTooManyRequests, 0, err.Error(), 10005, nil)
		case errors.Is(err, service.ErrSMSNotConfigured):
			memberRespond(c, http.StatusUnprocessableEntity, 0, resetSMSUnavailableMessage, codeSMSNotConfigured, nil)
		default:
			memberRespond(c, http.StatusBadGateway, 0, err.Error(), 10010, nil)
		}
		return
	}
	if sentCooldown > 0 {
		cooldown = sentCooldown
	}
	success(cooldown)
}

// handleResetPasswordBySMS implements action=reset_password_sms.
func (h *LegacyFrontHandler) handleResetPasswordBySMS(c *gin.Context, ip string) {
	if !h.rateLimitFailOpen(c, "member.reset_pw_sms:"+ip, resetSMSPwIPLimit, resetSMSPwIPWindow, 1) {
		memberRespond(c, http.StatusTooManyRequests, 0, resetSMSRateLimitedMessage, 10005, nil)
		return
	}
	phone := service.NormalizePhone(legacyPostString(c, "phone"))
	smsCode := strings.TrimSpace(legacyPostString(c, "sms_code"))
	password := legacyPostString(c, "password")

	if phone == "" || !service.ValidChinaMobile(phone) {
		memberRespond(c, http.StatusBadRequest, 0, "请输入正确的 11 位手机号", codePhoneInvalid, nil)
		return
	}
	if msg, code, ok := legacyValidateResetPassword(password); !ok {
		memberRespond(c, http.StatusBadRequest, 0, msg, code, nil)
		return
	}
	if smsCode == "" {
		memberRespond(c, http.StatusBadRequest, 0, resetSMSBadCodeMessage, codeSMSCodeInvalid, nil)
		return
	}
	smsCfg := h.runtimeCfg.SMSConfig()
	if h.sms == nil || !smsCfg.Configured() {
		memberRespond(c, http.StatusUnprocessableEntity, 0, resetSMSUnavailableMessage, codeSMSNotConfigured, nil)
		return
	}

	// Unknown phone, wrong code, expired code and consumed code all produce the
	// same 400 envelope so the endpoint cannot be used to probe accounts.
	m := h.findMemberByPhone(phone)
	if m == nil {
		memberRespond(c, http.StatusBadRequest, 0, resetSMSBadCodeMessage, codeSMSCodeInvalid, nil)
		return
	}
	if ok, _ := h.sms.VerifyResetCode(c.Request.Context(), phone, smsCode); !ok {
		memberRespond(c, http.StatusBadRequest, 0, resetSMSBadCodeMessage, codeSMSCodeInvalid, nil)
		return
	}
	// Consume atomically: two concurrent requests holding the same code race
	// for exactly one winner. Reset codes are single-use.
	if !h.sms.ConsumeResetCodeIfMatches(c.Request.Context(), phone, smsCode) {
		memberRespond(c, http.StatusBadRequest, 0, resetSMSBadCodeMessage, codeSMSCodeInvalid, nil)
		return
	}

	hash, err := pkg.HashPassword(password)
	if err != nil {
		memberRespond(c, http.StatusUnprocessableEntity, 0, resetSMSFailedMessage, 10010, nil)
		return
	}
	if err := h.applySMSPasswordReset(m, hash); err != nil {
		if h.logger != nil {
			h.logger.Warn("SMS password reset failed")
		}
		memberRespond(c, http.StatusUnprocessableEntity, 0, resetSMSFailedMessage, 10010, nil)
		return
	}
	// No session cookie / member token is issued: the user signs in again with
	// the new password, which also proves the reset worked.
	memberRespond(c, http.StatusOK, 1, "密码已重置，请使用新密码登录", 1, map[string]interface{}{"must_login": true})
}

// applySMSPasswordReset rotates the password hash, clears any emailed reset
// token, bumps token_version and revokes every existing session so stolen or
// old logins stop working immediately.
func (h *LegacyFrontHandler) applySMSPasswordReset(m *model.Member, hash string) error {
	if m == nil || m.ID == 0 || h.pdb() == nil {
		return errors.New("member or database unavailable")
	}
	if h.memberRepo != nil {
		if err := h.memberRepo.ResetPassword(m.ID, hash); err != nil {
			return err
		}
		// The password is already rotated at this point; later failures must not
		// turn a successful reset into an error response. They are logged because
		// leaving token_version / sessions untouched would weaken the guarantee.
		if err := h.memberRepo.SetResetToken(m.ID, "", nil); err != nil && h.logger != nil {
			h.logger.Warn("SMS password reset: clearing reset_token failed")
		}
		if err := h.memberRepo.BumpTokenVersion(m.ID); err != nil && h.logger != nil {
			h.logger.Warn("SMS password reset: bumping token_version failed")
		}
		if _, err := h.memberRepo.RevokeAllSessions(m.ID); err != nil && h.logger != nil {
			h.logger.Warn("SMS password reset: revoking member sessions failed")
		}
		return nil
	}
	// Fallback for handlers wired without a MemberRepo (the harness and cmd/server
	// always provide one; this keeps the flow working in minimal setups).
	res := h.pdb().Model(&model.Member{}).Where("id = ?", m.ID).Updates(map[string]interface{}{
		"password_hash":    hash,
		"reset_token":      "",
		"reset_expires_at": nil,
		"token_version":    gorm.Expr("token_version + 1"),
	})
	if res.Error != nil {
		return res.Error
	}
	h.revokeAllMemberSessions(m.ID)
	return nil
}
