package handler

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"dwz-admin/internal/model"
	"dwz-admin/internal/pkg"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
)

// v1.33 SMS registration: members may register with a phone number + SMS
// verification code when member.registration_mode is "both" or "phone". The
// phone is stored in normalised 11-digit form; because members.email is
// UNIQUE NOT NULL a phone-only account gets a synthetic address under the
// reserved .invalid TLD, which memberVisibleEmail hides from API responses.
const (
	memberPhoneEmailDomain = "@phone.invalid"

	// Legacy envelope codes for the SMS registration flow (10000-10027 taken).
	codeRegistrationClosed = 10030
	codeSMSNotConfigured   = 10031
	codePhoneInvalid       = 10032
	codePhoneTaken         = 10033
	codeSMSCodeInvalid     = 10034
)

func memberPhonePlaceholderEmail(phone string) string {
	return "sms_" + phone + memberPhoneEmailDomain
}

func memberEmailIsPlaceholder(email string) bool {
	return strings.HasSuffix(strings.ToLower(strings.TrimSpace(email)), memberPhoneEmailDomain)
}

// memberVisibleEmail hides the synthetic phone-registration address from
// member.php responses.
func memberVisibleEmail(email string) string {
	if memberEmailIsPlaceholder(email) {
		return ""
	}
	return email
}

// findMemberByPhone looks up a member by normalised phone number.
func (h *LegacyFrontHandler) findMemberByPhone(phone string) *model.Member {
	if phone == "" || h.pdb() == nil {
		return nil
	}
	var m model.Member
	if err := h.pdb().Where("phone = ?", phone).Limit(1).First(&m).Error; err != nil {
		return nil
	}
	return &m
}

// memberRegister handles the "register" action for the three registration
// modes: email (default, historical behaviour), both (email or phone) and
// phone (phone + SMS code mandatory).
func (h *LegacyFrontHandler) memberRegister(c *gin.Context, sess *legacySession, ip, ua string) {
	if !h.rateLimitFailOpen(c, "member.register:"+ip, 10, 3600, 1) {
		memberRespond(c, http.StatusTooManyRequests, 0, "注册过于频繁，请稍后再试", 10005, nil)
		return
	}
	if legacyPostString(c, "agree") != "1" {
		memberRespond(c, http.StatusBadRequest, 0, "请先阅读并同意《用户协议》与《隐私政策》", 10021, nil)
		return
	}
	if !h.runtimeCfg.RegistrationEnabled() {
		memberRespond(c, http.StatusForbidden, 0, "站点已关闭新用户注册", codeRegistrationClosed, nil)
		return
	}
	username := strings.TrimSpace(legacyPostString(c, "username"))
	email := strings.TrimSpace(legacyPostString(c, "email"))
	password := legacyPostString(c, "password")
	phone := service.NormalizePhone(legacyPostString(c, "phone"))
	smsCode := strings.TrimSpace(legacyPostString(c, "sms_code"))
	regType := strings.ToLower(strings.TrimSpace(legacyPostString(c, "register_type")))

	mode := h.runtimeCfg.RegistrationMode()
	usePhone := mode == "phone"
	if mode == "both" {
		usePhone = regType == "phone" || (regType == "" && (phone != "" || smsCode != ""))
	}
	if usePhone {
		h.registerByPhone(c, sess, ip, ua, username, email, password, phone, smsCode)
		return
	}
	if msg, code, ok := h.legacyRegisterMember(username, email, password); !ok {
		memberRespond(c, http.StatusBadRequest, 0, msg, code, nil)
		return
	}
	h.finishRegisterLogin(c, sess, ip, ua, username, password)
}

// registerByPhone completes a phone + SMS-code registration. It verifies the
// code before revealing whether the username / email / phone is taken so an
// attacker without a valid code cannot probe account existence here.
func (h *LegacyFrontHandler) registerByPhone(c *gin.Context, sess *legacySession, ip, ua, username, email, password, phone, smsCode string) {
	smsCfg := h.runtimeCfg.SMSConfig()
	if !smsCfg.Configured() {
		msg := "短信服务尚未配置，请使用邮箱注册或联系管理员"
		if h.runtimeCfg.RegistrationMode() == "phone" {
			msg = "站点已要求手机号注册，但短信服务尚未配置，请联系管理员"
		}
		memberRespond(c, http.StatusUnprocessableEntity, 0, msg, codeSMSNotConfigured, nil)
		return
	}
	if phone == "" || !service.ValidChinaMobile(phone) {
		memberRespond(c, http.StatusBadRequest, 0, "请输入正确的 11 位手机号", codePhoneInvalid, nil)
		return
	}
	if smsCode == "" {
		memberRespond(c, http.StatusBadRequest, 0, "请输入短信验证码", codeSMSCodeInvalid, nil)
		return
	}
	if msg, code, ok := legacyValidateRegisterCredentials(username, email, password, false); !ok {
		memberRespond(c, http.StatusBadRequest, 0, msg, code, nil)
		return
	}
	if ok, verifyMsg := h.sms.VerifyRegisterCode(c.Request.Context(), phone, smsCode); !ok {
		memberRespond(c, http.StatusBadRequest, 0, verifyMsg, codeSMSCodeInvalid, nil)
		return
	}
	if h.pdb() == nil {
		memberRespond(c, http.StatusServiceUnavailable, 0, "系统繁忙，请稍后再试", 10003, nil)
		return
	}
	if h.findMemberByPhone(phone) != nil {
		memberRespond(c, http.StatusBadRequest, 0, "该手机号已注册，请直接登录", codePhoneTaken, nil)
		return
	}
	var existing model.Member
	query := h.pdb().Where("username = ?", username)
	if email != "" {
		query = h.pdb().Where("username = ? OR email = ?", username, email)
	}
	if err := query.Limit(1).First(&existing).Error; err == nil {
		memberRespond(c, http.StatusBadRequest, 0, "注册信息已被占用，请更换后重试", 10017, nil)
		return
	}
	hash, err := pkg.HashPassword(password)
	if err != nil {
		memberRespond(c, http.StatusServiceUnavailable, 0, "系统繁忙，请稍后再试", 10003, nil)
		return
	}
	// The check above is intentionally non-consuming so a username/email
	// collision does not burn a valid code. Consumption happens here, right
	// before the INSERT, and is atomic (Redis Lua / mutex): when two requests
	// race with the same phone and code, only one can consume it and create an
	// account; the other gets the standard 10034 "验证码..." response.
	if !h.sms.ConsumeRegisterCodeIfMatches(c.Request.Context(), phone, smsCode) {
		memberRespond(c, http.StatusBadRequest, 0, "验证码不正确或已过期，请重新获取", codeSMSCodeInvalid, nil)
		return
	}
	storedEmail := email
	if storedEmail == "" {
		storedEmail = memberPhonePlaceholderEmail(phone)
	}
	m := model.Member{
		Username:      username,
		Email:         storedEmail,
		Phone:         phone,
		PhoneVerified: 1,
		PasswordHash:  hash,
		Status:        1,
	}
	if err := h.pdb().Create(&m).Error; err != nil {
		if legacyIsDuplicateError(err) {
			// v1.34 adds a unique index on members.phone (non-empty values via
			// the generated phone_unique column). A race that slips past the
			// pre-check lands here; give the user the phone-specific message
			// instead of the generic "信息已被占用".
			if legacyPhoneUniqueConflict(err) {
				memberRespond(c, http.StatusBadRequest, 0, "该手机号已注册，请直接登录", codePhoneTaken, nil)
				return
			}
			memberRespond(c, http.StatusBadRequest, 0, "注册信息已被占用，请更换后重试", 10017, nil)
			return
		}
		memberRespond(c, http.StatusServiceUnavailable, 0, "注册失败，请稍后再试", 10003, nil)
		return
	}
	h.finishRegisterLogin(c, sess, ip, ua, username, password)
}

// legacyPhoneUniqueConflict reports whether a duplicate-key error came from the
// members.phone unique index rather than username/email. MySQL names the index
// (uniq_members_phone_unique / phone_unique); SQLite reports the column.
func legacyPhoneUniqueConflict(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "phone_unique") ||
		strings.Contains(msg, "uniq_members_phone") ||
		strings.Contains(msg, "members.phone")
}

// finishRegisterLogin signs a freshly created member in and returns the legacy
// register envelope (shared by the email and phone paths).
func (h *LegacyFrontHandler) finishRegisterLogin(c *gin.Context, sess *legacySession, ip, ua, username, password string) {
	m, lmsg, lcode, _, lok := h.legacyMemberLogin(c, sess, username, password, ip, ua, "", "")
	if lok {
		setLegacyMemberTokenCookie(c, h.memberToken(m, sess))
		h.dispatchEvent("member.registered", map[string]interface{}{
			"member_id":  m.ID,
			"username":   m.Username,
			"email":      memberVisibleEmail(m.Email),
			"created_at": time.Now().Format(time.RFC3339),
		})
		memberRespond(c, http.StatusOK, 1, "注册成功", 1, map[string]interface{}{"member": legacyMemberViewOf(m)})
		return
	}
	_ = lmsg
	_ = lcode
	memberRespond(c, http.StatusOK, 1, "注册成功，请登录", 1, nil)
}

// handleSendSMSCode sends (or refuses to send) a registration verification
// code. It is rate limited by IP here; per-phone cooldown and the daily budget
// live in the SMSVerifier.
func (h *LegacyFrontHandler) handleSendSMSCode(c *gin.Context, ip string) {
	if !h.runtimeCfg.RegistrationEnabled() {
		memberRespond(c, http.StatusForbidden, 0, "站点已关闭新用户注册", codeRegistrationClosed, nil)
		return
	}
	if !h.rateLimitFailOpen(c, "member.sms:"+ip, 10, 600, 1) {
		memberRespond(c, http.StatusTooManyRequests, 0, "请求过于频繁，请稍后再试", 10005, nil)
		return
	}
	if h.runtimeCfg.RegistrationMode() == "email" {
		memberRespond(c, http.StatusUnprocessableEntity, 0, "当前站点未开启手机号注册，请使用邮箱注册", codePhoneInvalid, nil)
		return
	}
	smsCfg := h.runtimeCfg.SMSConfig()
	if !smsCfg.Configured() {
		memberRespond(c, http.StatusUnprocessableEntity, 0, "短信服务尚未配置，请联系管理员", codeSMSNotConfigured, nil)
		return
	}
	phone := service.NormalizePhone(legacyPostString(c, "phone"))
	if phone == "" || !service.ValidChinaMobile(phone) {
		memberRespond(c, http.StatusBadRequest, 0, "请输入正确的 11 位手机号", codePhoneInvalid, nil)
		return
	}
	if h.findMemberByPhone(phone) != nil {
		memberRespond(c, http.StatusBadRequest, 0, "该手机号已注册，请直接登录", codePhoneTaken, nil)
		return
	}
	cooldown, err := h.sms.SendRegisterCode(c.Request.Context(), phone)
	if err != nil {
		var cd *service.SMSCooldownError
		switch {
		case errors.As(err, &cd):
			memberRespond(c, http.StatusTooManyRequests, 0, err.Error(), 10005, nil)
		case errors.Is(err, service.ErrSMSDailyLimit):
			memberRespond(c, http.StatusTooManyRequests, 0, err.Error(), 10005, nil)
		case errors.Is(err, service.ErrSMSGlobalBudget):
			memberRespond(c, http.StatusTooManyRequests, 0, err.Error(), 10005, nil)
		case errors.Is(err, service.ErrSMSNotConfigured):
			memberRespond(c, http.StatusUnprocessableEntity, 0, "短信服务尚未配置，请联系管理员", codeSMSNotConfigured, nil)
		default:
			memberRespond(c, http.StatusBadGateway, 0, err.Error(), 10010, nil)
		}
		return
	}
	memberRespond(c, http.StatusOK, 1, "验证码已发送，请注意查收", 1, map[string]interface{}{
		"cooldown": cooldown,
		"ttl":      smsCfg.CodeTTL,
	})
}
