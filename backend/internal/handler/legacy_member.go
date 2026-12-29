package handler

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"dwz-admin/internal/model"
	"dwz-admin/internal/pkg"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

var legacyUsernamePattern = regexp.MustCompile(`^[A-Za-z0-9_\x{4e00}-\x{9fa5}]+$`)

// legacyDummyBcryptHash is compared against when a login names an unknown user
// so the response time does not reveal whether the username exists.
const legacyDummyBcryptHash = "$2a$10$7EqJtq98hPqEX7fNZaFWoOa5QYYhQ1JbYh8v3YhZ1G6e8YhZ1G6e"

func legacyMemberViewOf(m *model.Member) *legacyMemberView {
	if m == nil {
		return nil
	}
	return &legacyMemberView{
		ID:            m.ID,
		Username:      m.Username,
		Email:         memberVisibleEmail(m.Email),
		Status:        m.Status,
		EmailVerified: m.EmailVerified,
		Phone:         m.Phone,
		PhoneVerified: m.PhoneVerified,
		TokenVersion:  m.TokenVersion,
		TotpEnabled:   m.TotpEnabled,
		CreatedAt:     legacyFormatTime(m.CreatedAt),
	}
}

// memberRespond renders the member.php envelope: {code, msg, result, data?}.
func memberRespond(c *gin.Context, status, code int, msg string, result int, data interface{}) {
	payload := map[string]interface{}{"code": code, "msg": msg, "result": result}
	if data != nil {
		payload["data"] = data
	}
	legacyWriteJSON(c, status, payload)
}

func (h *LegacyFrontHandler) findMemberByIDAny(id uint64) *model.Member {
	if id == 0 || h.pdb() == nil {
		return nil
	}
	var m model.Member
	if err := h.pdb().Where("id = ?", id).Limit(1).First(&m).Error; err != nil {
		return nil
	}
	return &m
}

func (h *LegacyFrontHandler) findActiveMemberByID(id uint64) *model.Member {
	m := h.findMemberByIDAny(id)
	if m == nil || m.Status != 1 {
		return nil
	}
	return m
}

func (h *LegacyFrontHandler) findMemberByUsername(username string) *model.Member {
	if username == "" || h.pdb() == nil {
		return nil
	}
	var m model.Member
	if err := h.pdb().Where("username = ?", username).Limit(1).First(&m).Error; err != nil {
		return nil
	}
	return &m
}

// currentMember mirrors member_current(): loads the member row, verifies the
// token_version watermark and (when the session carries a jti) that the
// per-device member_sessions row is still active. Any failure clears the
// identity keys but keeps the CSRF token, exactly like PHP did.
func (h *LegacyFrontHandler) currentMember(c *gin.Context, sess *legacySession) *model.Member {
	if sess == nil || sess.MemberID == 0 {
		return nil
	}
	clearIdentity := func() *model.Member {
		sess.MemberID = 0
		sess.JTI = ""
		sess.TokenVersion = 0
		setLegacySessionCookie(c, sess)
		return nil
	}
	m := h.findActiveMemberByID(sess.MemberID)
	if m == nil {
		return clearIdentity()
	}
	if sess.TokenVersion != m.TokenVersion {
		return clearIdentity()
	}
	if sess.JTI != "" && h.pdb() != nil {
		var row model.MemberSession
		err := h.pdb().Where("session_id = ? AND member_id = ?", sess.JTI, m.ID).Limit(1).First(&row).Error
		if err != nil || row.RevokedAt != nil {
			return clearIdentity()
		}
	}
	return m
}

func (h *LegacyFrontHandler) memberToken(m *model.Member, sess *legacySession) string {
	if m == nil || sess == nil {
		return ""
	}
	tok, err := pkg.GenerateMemberTokenWithSession(m.ID, m.Username, m.TokenVersion, sess.JTI)
	if err != nil {
		return ""
	}
	return tok
}

func (h *LegacyFrontHandler) recordMemberSession(memberID uint64, jti, ip, ua string) {
	if h.pdb() == nil || memberID == 0 || jti == "" {
		return
	}
	now := time.Now()
	if len(ip) > 45 {
		ip = ip[:45]
	}
	if len(ua) > 255 {
		ua = ua[:255]
	}
	device := pkg.DeviceNameFromUA(ua)
	if len(device) > 64 {
		device = device[:64]
	}
	var existing model.MemberSession
	err := h.pdb().Where("session_id = ?", jti).Limit(1).First(&existing).Error
	if err == nil {
		_ = h.pdb().Model(&model.MemberSession{}).Where("id = ?", existing.ID).Update("last_active_at", now).Error
		return
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		if h.logger != nil {
			h.logger.Warn("member_sessions lookup failed")
		}
		return
	}
	row := model.MemberSession{
		MemberID:     memberID,
		SessionID:    jti,
		IP:           ip,
		UserAgent:    ua,
		Device:       device,
		CreatedAt:    now,
		LastActiveAt: now,
	}
	if err := h.pdb().Create(&row).Error; err != nil {
		if h.logger != nil {
			h.logger.Warn("member_sessions insert failed")
		}
	}
}

func (h *LegacyFrontHandler) revokeAllMemberSessions(memberID uint64) {
	if h.pdb() == nil || memberID == 0 {
		return
	}
	now := time.Now()
	_ = h.pdb().Model(&model.MemberSession{}).
		Where("member_id = ? AND revoked_at IS NULL", memberID).
		Update("revoked_at", now).Error
}

// legacyMemberSyncSession makes sure a logged-in legacy session owns a
// member_sessions row and remembers the token_version watermark.
func (h *LegacyFrontHandler) legacyMemberSyncSession(c *gin.Context, sess *legacySession, m *model.Member) {
	if m == nil || sess == nil {
		return
	}
	if sess.JTI == "" {
		sess.JTI = legacyRandomHex(16)
		h.recordMemberSession(m.ID, sess.JTI, c.ClientIP(), c.Request.UserAgent())
	}
	sess.TokenVersion = m.TokenVersion
	setLegacySessionCookie(c, sess)
}

// legacySecondFactorResult mirrors member_check_second_factor().
type legacySecondFactorResult struct {
	OK       bool
	Required bool
	Msg      string
	Code     int
}

func (h *LegacyFrontHandler) legacyCheckSecondFactor(m *model.Member, totpCode, recoveryCode string) legacySecondFactorResult {
	if m == nil {
		return legacySecondFactorResult{Msg: "请先登录", Code: 10015}
	}
	if m.TotpEnabled != 1 {
		return legacySecondFactorResult{OK: true}
	}
	totpCode = strings.TrimSpace(totpCode)
	recoveryCode = strings.TrimSpace(recoveryCode)
	if totpCode == "" && recoveryCode == "" {
		return legacySecondFactorResult{Required: true, Msg: "请输入两步验证码或恢复码", Code: 10026}
	}
	if totpCode != "" {
		if secret, err := pkg.MemberTotpDecrypt(m.TotpSecret, legacyMemberSecret()); err == nil && secret != "" && pkg.ValidateTotp(totpCode, secret) {
			return legacySecondFactorResult{OK: true}
		}
	}
	if recoveryCode != "" {
		oldJSON := m.TotpRecoveryCodes
		nextJSON, matched := pkg.ConsumeRecoveryCode(oldJSON, recoveryCode)
		if matched {
			consumed := false
			if h.memberRepo != nil {
				if ok, err := h.memberRepo.ConsumeRecoveryCode(m.ID, oldJSON, nextJSON); err == nil {
					consumed = ok
				}
			} else if h.pdb() != nil {
				res := h.pdb().Model(&model.Member{}).
					Where("id = ? AND totp_recovery_codes = ?", m.ID, oldJSON).
					Update("totp_recovery_codes", nextJSON)
				consumed = res.Error == nil && res.RowsAffected == 1
			}
			if consumed {
				return legacySecondFactorResult{OK: true}
			}
		}
	}
	return legacySecondFactorResult{Msg: "两步验证码不正确", Code: 10027}
}

// legacyMemberLogin mirrors member_login(): per-username lockout, password
// verification, status check, optional TOTP/recovery second factor, then a new
// per-device session row + jti bound into the session cookie.
func (h *LegacyFrontHandler) legacyMemberLogin(c *gin.Context, sess *legacySession, username, password, ip, ua, totpCode, recoveryCode string) (m *model.Member, msg string, code int, totpRequired bool, ok bool) {
	username = strings.TrimSpace(username)
	lower := strings.ToLower(username)
	if !h.rateLimitFailClosed(c, "user:"+lower, 8, 900, 1) {
		return nil, "尝试次数过多，账号已临时锁定，请 15 分钟后再试", 10021, false, false
	}
	row := h.findMemberByUsername(username)
	if row == nil {
		// v1.33: a member registered by phone may sign in with that number.
		if phone := service.NormalizePhone(username); service.ValidChinaMobile(phone) {
			row = h.findMemberByPhone(phone)
		}
	}
	if row == nil {
		_ = pkg.CheckPassword(legacyDummyBcryptHash, password)
		return nil, "用户名或密码错误", 10018, false, false
	}
	if !pkg.CheckPassword(row.PasswordHash, password) {
		return nil, "用户名或密码错误", 10018, false, false
	}
	if row.Status != 1 {
		return nil, "账号已被禁用", 10019, false, false
	}
	h.rateLimitReset(c, "user:"+lower)

	if row.TotpEnabled == 1 {
		totpCode = strings.TrimSpace(totpCode)
		recoveryCode = strings.TrimSpace(recoveryCode)
		if totpCode == "" && recoveryCode == "" {
			return nil, "请输入两步验证码", 10026, true, false
		}
		if !h.rateLimitFailClosed(c, "member.totp:"+lower, 8, 900, 1) {
			return nil, "两步验证尝试次数过多，请 15 分钟后再试", 10021, false, false
		}
		sf := h.legacyCheckSecondFactor(row, totpCode, recoveryCode)
		if !sf.OK {
			return nil, sf.Msg, sf.Code, false, false
		}
		h.rateLimitReset(c, "member.totp:"+lower)
	}

	jti := legacyRandomHex(16)
	h.recordMemberSession(row.ID, jti, ip, ua)
	now := time.Now()
	if len(ip) > 45 {
		ip = ip[:45]
	}
	_ = h.pdb().Model(&model.Member{}).Where("id = ?", row.ID).
		Updates(map[string]interface{}{"last_login_at": now, "last_login_ip": ip}).Error
	if sess.TokenVersion == 0 && sess.MemberID == 0 {
		// keep CSRF; nothing else to carry over
	}
	sess.MemberID = row.ID
	sess.JTI = jti
	sess.TokenVersion = row.TokenVersion
	setLegacySessionCookie(c, sess)
	return row, "", 1, false, true
}

// legacyValidateRegisterCredentials holds the shared username / email /
// password rules for both the email and the phone registration paths. When
// requireEmail is false an empty email is accepted (phone registration stores
// a placeholder address instead).
func legacyValidateRegisterCredentials(username, email, password string, requireEmail bool) (msg string, code int, ok bool) {
	username = strings.TrimSpace(username)
	email = strings.TrimSpace(email)
	if len(username) < 2 || len(username) > 32 {
		return "用户名长度需为 2-32 位", 10016, false
	}
	if !legacyUsernamePattern.MatchString(username) {
		return "用户名仅支持字母、数字、下划线或中文", 10016, false
	}
	if requireEmail || email != "" {
		if !legacyValidEmail(email) {
			return "邮箱格式不正确", 10016, false
		}
	}
	if len(password) < 8 || len(password) > 64 {
		return "密码长度需为 8-64 位", 10016, false
	}
	if !legacyPasswordHasLetterAndDigit(password) {
		return "密码需同时包含字母和数字", 10016, false
	}
	return "", 0, true
}

// legacyRegisterMember mirrors member_register(). It returns ok=false with the
// legacy message/code pair on validation or persistence failure.
func (h *LegacyFrontHandler) legacyRegisterMember(username, email, password string) (msg string, code int, ok bool) {
	username = strings.TrimSpace(username)
	email = strings.TrimSpace(email)
	if msg, code, ok := legacyValidateRegisterCredentials(username, email, password, true); !ok {
		return msg, code, false
	}
	if h.pdb() == nil {
		return "系统繁忙，请稍后再试", 10003, false
	}
	var existing model.Member
	if err := h.pdb().Where("username = ? OR email = ?", username, email).Limit(1).First(&existing).Error; err == nil {
		return "注册信息已被占用，请更换后重试", 10017, false
	}
	hash, err := pkg.HashPassword(password)
	if err != nil {
		return "系统繁忙，请稍后再试", 10003, false
	}
	m := model.Member{
		Username:     username,
		Email:        email,
		PasswordHash: hash,
		Status:       1,
	}
	if err := h.pdb().Create(&m).Error; err != nil {
		if legacyIsDuplicateError(err) {
			return "注册信息已被占用，请更换后重试", 10017, false
		}
		return "注册失败，请稍后再试", 10003, false
	}
	return "", 0, true
}

func legacyPasswordHasLetterAndDigit(pw string) bool {
	hasLetter, hasDigit := false, false
	for i := 0; i < len(pw); i++ {
		ch := pw[i]
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') {
			hasLetter = true
		}
		if ch >= '0' && ch <= '9' {
			hasDigit = true
		}
	}
	return hasLetter && hasDigit
}

func legacyIsDuplicateError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "Duplicate entry") || strings.Contains(msg, "UNIQUE constraint failed") || strings.Contains(msg, "1062")
}

func (h *LegacyFrontHandler) legacyMemberLogout(c *gin.Context, sess *legacySession) {
	if sess.MemberID > 0 && h.pdb() != nil {
		if sess.JTI != "" {
			now := time.Now()
			_ = h.pdb().Model(&model.MemberSession{}).
				Where("member_id = ? AND session_id = ? AND revoked_at IS NULL", sess.MemberID, sess.JTI).
				Update("revoked_at", now).Error
		} else {
			_ = h.pdb().Model(&model.Member{}).Where("id = ?", sess.MemberID).
				UpdateColumn("token_version", gorm.Expr("token_version + 1")).Error
			h.revokeAllMemberSessions(sess.MemberID)
		}
	}
	clearLegacySessionCookie(c)
	setLegacyMemberTokenCookie(c, "")
	if sess != nil {
		sess.MemberID = 0
		sess.JTI = ""
		sess.TokenVersion = 0
		sess.CSRF = ""
	}
}

// Member handles /member.php: session bootstrap, CSRF token issue, register,
// login (with optional TOTP / recovery code), logout, password/email changes,
// SMS password recovery, account closure and my_links. GET/HEAD only serve the
// read-only actions; all mutations require POST + the session CSRF token.
func (h *LegacyFrontHandler) Member(c *gin.Context) {
	method := strings.ToUpper(c.Request.Method)
	action := strings.TrimSpace(legacyRequestString(c, "action"))
	readOnly := action == "" || action == "session" || action == "me" || action == "my_links"

	methodNotAllowed := func() {
		c.Header("Allow", "GET, POST")
		c.Header("Content-Type", "application/json; charset=utf-8")
		legacyWriteJSON(c, http.StatusMethodNotAllowed, map[string]interface{}{"code": 0, "msg": "method not allowed", "result": 10010})
	}
	if method == http.MethodOptions {
		c.Header("Allow", "GET, POST, OPTIONS")
		c.Status(http.StatusNoContent)
		return
	}
	if method != http.MethodPost {
		if (method != http.MethodGet && method != http.MethodHead) || !readOnly {
			methodNotAllowed()
			return
		}
	}
	c.Header("Cache-Control", "no-store, private")
	c.Header("Pragma", "no-cache")

	sess := loadLegacySession(c)
	csrf := strings.TrimSpace(legacyPostString(c, "csrf"))
	if action == "register" || action == "send_sms_code" || action == "send_reset_sms_code" ||
		action == "reset_password_sms" || action == "login" || action == "logout" ||
		action == "change_password" || action == "change_email" || action == "close_account" {
		if !legacyCSRFEqual(sess.CSRF, csrf) {
			memberRespond(c, http.StatusForbidden, 0, "页面已过期，请刷新后重试", 10020, nil)
			return
		}
	}

	ip := c.ClientIP()
	ua := c.Request.UserAgent()

	switch action {
	case "register":
		h.memberRegister(c, sess, ip, ua)
		return

	case "send_sms_code":
		h.handleSendSMSCode(c, ip)
		return

	case "send_reset_sms_code":
		h.handleSendResetSMSCode(c, ip)
		return

	case "reset_password_sms":
		h.handleResetPasswordBySMS(c, ip)
		return

	case "login":
		if !h.rateLimitFailOpen(c, "member.login:"+ip, 20, 60, 1) {
			memberRespond(c, http.StatusTooManyRequests, 0, "请求过于频繁，请稍后再试", 10005, nil)
			return
		}
		username := strings.TrimSpace(legacyPostString(c, "username"))
		password := legacyPostString(c, "password")
		totpCode := strings.TrimSpace(legacyPostString(c, "totp_code"))
		recoveryCode := strings.TrimSpace(legacyPostString(c, "recovery_code"))
		m, msg, code, totpRequired, ok := h.legacyMemberLogin(c, sess, username, password, ip, ua, totpCode, recoveryCode)
		if !ok {
			var data interface{}
			if totpRequired {
				data = map[string]interface{}{"totp_required": true}
			}
			memberRespond(c, http.StatusUnauthorized, 0, msg, code, data)
			return
		}
		setLegacyMemberTokenCookie(c, h.memberToken(m, sess))
		memberRespond(c, http.StatusOK, 1, "登录成功", 1, map[string]interface{}{"member": legacyMemberViewOf(m)})
		return

	case "logout":
		h.legacyMemberLogout(c, sess)
		memberRespond(c, http.StatusOK, 1, "已退出登录", 1, nil)
		return

	case "change_password":
		m := h.currentMember(c, sess)
		if m == nil {
			memberRespond(c, http.StatusUnauthorized, 0, "请先登录后再使用", 10015, nil)
			return
		}
		if !h.rateLimitFailOpen(c, "member.change_pw:"+strconv.FormatUint(m.ID, 10), 5, 3600, 1) {
			memberRespond(c, http.StatusTooManyRequests, 0, "操作过于频繁，请稍后再试", 10005, nil)
			return
		}
		current := legacyPostString(c, "current_password")
		newPassword := legacyPostString(c, "new_password")
		totpCode := strings.TrimSpace(legacyPostString(c, "totp_code"))
		recoveryCode := strings.TrimSpace(legacyPostString(c, "recovery_code"))
		if len(newPassword) < 8 || len(newPassword) > 64 || !legacyPasswordHasLetterAndDigit(newPassword) {
			memberRespond(c, http.StatusUnprocessableEntity, 0, "密码需 8-64 位且同时包含字母和数字", 10021, nil)
			return
		}
		if !pkg.CheckPassword(m.PasswordHash, current) {
			memberRespond(c, http.StatusUnprocessableEntity, 0, "当前密码不正确", 10022, nil)
			return
		}
		if sf := h.legacyCheckSecondFactor(m, totpCode, recoveryCode); !sf.OK {
			var data interface{}
			if sf.Required {
				data = map[string]interface{}{"totp_required": true}
			}
			memberRespond(c, http.StatusUnprocessableEntity, 0, sf.Msg, sf.Code, data)
			return
		}
		hash, err := pkg.HashPassword(newPassword)
		if err != nil {
			memberRespond(c, http.StatusUnprocessableEntity, 0, "修改失败，请稍后重试", 10010, nil)
			return
		}
		res := h.pdb().Model(&model.Member{}).Where("id = ?", m.ID).
			Updates(map[string]interface{}{"password_hash": hash, "token_version": gorm.Expr("token_version + 1")})
		if res.Error != nil {
			memberRespond(c, http.StatusUnprocessableEntity, 0, "修改失败，请稍后重试", 10010, nil)
			return
		}
		h.revokeAllMemberSessions(m.ID)
		clearLegacySessionCookie(c)
		setLegacyMemberTokenCookie(c, "")
		if sess != nil {
			sess.MemberID, sess.JTI, sess.TokenVersion, sess.CSRF = 0, "", 0, ""
		}
		memberRespond(c, http.StatusOK, 1, "密码已修改，请用新密码重新登录", 1, map[string]interface{}{"must_login": true})
		return

	case "change_email":
		m := h.currentMember(c, sess)
		if m == nil {
			memberRespond(c, http.StatusUnauthorized, 0, "请先登录后再使用", 10015, nil)
			return
		}
		if !h.rateLimitFailOpen(c, "member.change_email:"+strconv.FormatUint(m.ID, 10), 5, 3600, 1) {
			memberRespond(c, http.StatusTooManyRequests, 0, "操作过于频繁，请稍后再试", 10005, nil)
			return
		}
		password := legacyPostString(c, "password")
		email := strings.ToLower(strings.TrimSpace(legacyPostString(c, "email")))
		totpCode := strings.TrimSpace(legacyPostString(c, "totp_code"))
		recoveryCode := strings.TrimSpace(legacyPostString(c, "recovery_code"))
		if !legacyValidEmail(email) {
			memberRespond(c, http.StatusUnprocessableEntity, 0, "邮箱格式不正确", 10023, nil)
			return
		}
		if !pkg.CheckPassword(m.PasswordHash, password) {
			memberRespond(c, http.StatusUnprocessableEntity, 0, "密码不正确", 10022, nil)
			return
		}
		if sf := h.legacyCheckSecondFactor(m, totpCode, recoveryCode); !sf.OK {
			var data interface{}
			if sf.Required {
				data = map[string]interface{}{"totp_required": true}
			}
			memberRespond(c, http.StatusUnprocessableEntity, 0, sf.Msg, sf.Code, data)
			return
		}
		var taken int64
		_ = h.pdb().Model(&model.Member{}).Where("email = ? AND id <> ?", email, m.ID).Count(&taken).Error
		if taken > 0 {
			memberRespond(c, http.StatusUnprocessableEntity, 0, "该邮箱已被使用", 10024, nil)
			return
		}
		res := h.pdb().Model(&model.Member{}).Where("id = ?", m.ID).Updates(map[string]interface{}{
			"email":             email,
			"email_verified":    0,
			"verify_token":      "",
			"verify_expires_at": nil,
			"token_version":     gorm.Expr("token_version + 1"),
		})
		if res.Error != nil {
			memberRespond(c, http.StatusUnprocessableEntity, 0, "修改失败，请稍后重试", 10010, nil)
			return
		}
		h.revokeAllMemberSessions(m.ID)
		clearLegacySessionCookie(c)
		setLegacyMemberTokenCookie(c, "")
		if sess != nil {
			sess.MemberID, sess.JTI, sess.TokenVersion, sess.CSRF = 0, "", 0, ""
		}
		memberRespond(c, http.StatusOK, 1, "邮箱已修改，请重新验证并登录", 1, map[string]interface{}{"must_login": true})
		return

	case "close_account":
		m := h.currentMember(c, sess)
		if m == nil {
			memberRespond(c, http.StatusUnauthorized, 0, "请先登录后再使用", 10015, nil)
			return
		}
		if !h.rateLimitFailOpen(c, "member.close_account:"+strconv.FormatUint(m.ID, 10), 3, 3600, 1) {
			memberRespond(c, http.StatusTooManyRequests, 0, "操作过于频繁，请稍后再试", 10005, nil)
			return
		}
		password := legacyPostString(c, "password")
		confirm := strings.TrimSpace(legacyPostString(c, "confirm"))
		totpCode := strings.TrimSpace(legacyPostString(c, "totp_code"))
		recoveryCode := strings.TrimSpace(legacyPostString(c, "recovery_code"))
		if confirm != "DELETE" {
			memberRespond(c, http.StatusUnprocessableEntity, 0, "请输入 DELETE 确认注销", 10025, nil)
			return
		}
		if !pkg.CheckPassword(m.PasswordHash, password) {
			memberRespond(c, http.StatusUnprocessableEntity, 0, "密码不正确", 10022, nil)
			return
		}
		if sf := h.legacyCheckSecondFactor(m, totpCode, recoveryCode); !sf.OK {
			var data interface{}
			if sf.Required {
				data = map[string]interface{}{"totp_required": true}
			}
			memberRespond(c, http.StatusUnprocessableEntity, 0, sf.Msg, sf.Code, data)
			return
		}
		res := h.pdb().Model(&model.Member{}).Where("id = ?", m.ID).Updates(map[string]interface{}{
			"status":        0,
			"token_version": gorm.Expr("token_version + 1"),
		})
		if res.Error != nil {
			memberRespond(c, http.StatusUnprocessableEntity, 0, "注销失败，请稍后重试", 10010, nil)
			return
		}
		h.revokeAllMemberSessions(m.ID)
		h.stopMemberShortLinks(c.Request.Context(), m.ID)
		clearLegacySessionCookie(c)
		setLegacyMemberTokenCookie(c, "")
		if sess != nil {
			sess.MemberID, sess.JTI, sess.TokenVersion, sess.CSRF = 0, "", 0, ""
		}
		memberRespond(c, http.StatusOK, 1, "账号已注销", 1, map[string]interface{}{"must_login": true})
		return

	case "my_links":
		m := h.currentMember(c, sess)
		if m == nil {
			memberRespond(c, http.StatusUnauthorized, 0, "请先登录", 10015, nil)
			return
		}
		page := 1
		if raw := legacyRequestString(c, "page"); raw != "" {
			if n, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil && n > 1 {
				page = n
			}
		}
		perPage := 20
		if raw := legacyRequestString(c, "per_page"); raw != "" {
			if n, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil {
				if n < 1 {
					n = 1
				}
				if n > 100 {
					n = 100
				}
				perPage = n
			}
		}
		offset := (page - 1) * perPage
		list := make([]interface{}, 0)
		var total int64
		if h.adminDB != nil {
			_ = h.adminDB.Model(&model.ShortUrl{}).
				Where("member_id = ? AND deleted_at IS NULL", m.ID).Count(&total).Error
			var rows []model.ShortUrl
			_ = h.adminDB.Where("member_id = ? AND deleted_at IS NULL", m.ID).
				Order("id DESC").Limit(perPage).Offset(offset).Find(&rows).Error
			for _, row := range rows {
				item := map[string]interface{}{
					"uid":        row.UID,
					"long_url":   row.LongURL,
					"clicks":     row.Clicks,
					"expire_at":  legacyFormatTimePtr(row.ExpireAt),
					"created_at": legacyFormatTime(row.CreatedAt),
					"short_url":  h.legacyPublicShortURL(row.UID, row.DomainID, m.ID),
				}
				list = append(list, item)
			}
		}
		memberRespond(c, http.StatusOK, 1, "ok", 1, map[string]interface{}{
			"list": list, "total": total, "page": page, "per_page": perPage,
		})
		return
	}

	// Default (and unknown read-only) action: session bootstrap.
	m := h.currentMember(c, sess)
	if m != nil {
		h.legacyMemberSyncSession(c, sess, m)
		setLegacyMemberTokenCookie(c, h.memberToken(m, sess))
	} else {
		setLegacyMemberTokenCookie(c, "")
	}
	setLegacySessionCookie(c, sess)
	requireReg := false
	batchMax := 100
	if h.runtimeCfg != nil {
		requireReg = h.runtimeCfg.RequireRegistration()
		batchMax = h.runtimeCfg.BatchMaxURLs()
	}
	var memberValue interface{}
	if m != nil {
		memberValue = legacyMemberViewOf(m)
	}
	smsCfg := h.runtimeCfg.SMSConfig()
	memberRespond(c, http.StatusOK, 1, "ok", 1, map[string]interface{}{
		"member":               memberValue,
		"csrf":                 sess.CSRF,
		"require_registration": requireReg,
		"batch_max":            batchMax,
		"registration_enabled": h.runtimeCfg.RegistrationEnabled(),
		"registration_mode":    h.runtimeCfg.RegistrationMode(),
		"sms_available":        smsCfg.Configured(),
		"sms_cooldown":         smsCfg.SendInterval,
	})
}

// stopMemberShortLinks disables every live link owned by a member in both the
// admin short_urls table and the legacy wjoy_log mirror, and drops the Go
// redirect cache entries immediately.
func (h *LegacyFrontHandler) stopMemberShortLinks(ctx context.Context, memberID uint64) {
	if memberID == 0 {
		return
	}
	uids := make([]string, 0)
	if h.adminDB != nil {
		var rows []struct{ UID string }
		_ = h.adminDB.Table("short_urls").Select("uid").
			Where("member_id = ? AND deleted_at IS NULL", memberID).Scan(&rows).Error
		for _, r := range rows {
			if r.UID != "" {
				uids = append(uids, r.UID)
			}
		}
		_ = h.adminDB.Model(&model.ShortUrl{}).
			Where("member_id = ? AND deleted_at IS NULL", memberID).
			Update("status", 0).Error
	}
	if pdb := h.pdb(); pdb != nil && len(uids) > 0 {
		_ = pdb.Table("wjoy_log").Where("uid IN ?", uids).Update("status", 0).Error
	}
	if h.rdb != nil {
		keys := make([]string, 0, len(uids))
		for _, uid := range uids {
			keys = append(keys, "shorturl:"+uid)
		}
		if len(keys) > 0 {
			_ = h.rdb.Del(ctx, keys...).Err()
		}
	}
}
