package handler

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"strconv"
	"strings"
	"time"

	"dwz-admin/internal/model"
	"dwz-admin/internal/pkg"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
)

// MailTester is the slice of *service.EmailService the admin "send test mail"
// endpoint needs. Keeping it an interface lets handler tests verify the HTTP
// contract without opening a real SMTP connection.
type MailTester interface {
	Enabled() bool
	DefaultRecipient() string
	SendKind(kind, to, subject, body string) error
}

type ConfigHandler struct {
	svc      service.ConfigService
	auditSvc service.AuditService
	mail     MailTester
	limiter  *pkg.RateLimiter
	// totpEnabled reports whether an admin account has TOTP bound. Used to stop
	// an operator from enabling the mandatory-2FA policy without owning a token
	// (which would lock them out on the next login).
	totpEnabled func(userID uint64) (bool, error)
}

func NewConfigHandler(svc service.ConfigService, auditSvc service.AuditService) *ConfigHandler {
	return &ConfigHandler{svc: svc, auditSvc: auditSvc}
}

// WithTotpChecker wires the TOTP status lookup for the 2FA policy guard.
func (h *ConfigHandler) WithTotpChecker(fn func(uint64) (bool, error)) *ConfigHandler {
	h.totpEnabled = fn
	return h
}

func configValueTruthy(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "on", "yes", "启用":
		return true
	}
	return false
}

// ensureOperatorHas2FA rejects enabling the mandatory-2FA policy unless the
// acting admin already has a TOTP secret. Without this guard the save would
// succeed and the operator would be locked out of the next login.
func (h *ConfigHandler) ensureOperatorHas2FA(c *gin.Context) bool {
	return h.ensureOperatorHasTOTP(c, "请先为当前管理员账号绑定动态口令，再开启强制两步验证")
}

// ensureOperatorHasTOTP is the shared guard for security policies that require
// the operator to hold a TOTP token (mandatory sign-in 2FA, high-risk step-up).
func (h *ConfigHandler) ensureOperatorHasTOTP(c *gin.Context, denyMessage string) bool {
	if h.totpEnabled == nil {
		pkg.Fail(c, http.StatusServiceUnavailable, pkg.CodeInternalError, "暂时无法校验两步验证状态，请稍后再试")
		return false
	}
	ok, err := h.totpEnabled(c.GetUint64("user_id"))
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "校验当前账号两步验证状态失败，请稍后再试")
		return false
	}
	if !ok {
		pkg.Fail(c, http.StatusUnprocessableEntity, pkg.CodeValidation, denyMessage)
		return false
	}
	return true
}

// WithMail wires the mail service used by the "send test mail" action.
func (h *ConfigHandler) WithMail(m MailTester) *ConfigHandler {
	h.mail = m
	return h
}

// WithLimiter wires the per-admin quota that bounds test-mail sends.
func (h *ConfigHandler) WithLimiter(rl *pkg.RateLimiter) *ConfigHandler {
	h.limiter = rl
	return h
}

// testMailMaxPerWindow bounds probes per admin account. Test mail is an
// authenticated action, but an unbounded endpoint would still turn a stolen
// super_admin session into an outbound spam relay; the quota matches the
// notification path's scale.
const (
	testMailMaxPerWindow = 5
	testMailWindow       = 10 * time.Minute
)

type SendTestMailRequest struct {
	// To is optional; empty targets the configured From / SMTP account.
	To string `json:"to"`
}

// SendTestMail delivers one probe email using the currently effective SMTP
// settings (admin catalog first, SMTP_* env fallback). It reports the concrete
// transport error so misconfigured host/port/TLS/credentials can be corrected
// without reading container logs.
func (h *ConfigHandler) SendTestMail(c *gin.Context) {
	var req SendTestMailRequest
	if c.Request.Body != nil && c.Request.ContentLength != 0 {
		if err := c.ShouldBindJSON(&req); err != nil {
			pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "请求格式不正确")
			return
		}
	}
	if h.mail == nil || !h.mail.Enabled() {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "邮件服务尚未配置：请先填写邮件服务器地址、发信账号与密码并保存更改")
		return
	}
	to := strings.TrimSpace(req.To)
	if to == "" {
		to = strings.TrimSpace(h.mail.DefaultRecipient())
	}
	addr, err := mail.ParseAddress(to)
	if err != nil || addr.Address != to {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "收件邮箱格式不正确，请检查后重试")
		return
	}
	userID := c.GetUint64("user_id")
	if h.limiter != nil {
		ok, lerr := h.limiter.Allow(c.Request.Context(), "mailtest:"+strconv.FormatUint(userID, 10), testMailMaxPerWindow, testMailWindow)
		if lerr != nil {
			pkg.Fail(c, http.StatusServiceUnavailable, pkg.CodeInternalError, "限流服务暂不可用，请稍后再试")
			return
		}
		if !ok {
			pkg.Fail(c, http.StatusTooManyRequests, pkg.CodeRateLimit, "测试邮件发送过于频繁，请稍后再试")
			return
		}
	}

	subject := "邮件推送测试 - 短网址"
	body := fmt.Sprintf("这是一封来自短网址管理后台的测试邮件。\n\n"+
		"收到本邮件说明邮件推送配置已经生效：会员邮箱验证、找回密码、短链到期提醒与举报处理结果通知均可正常送达。\n\n"+
		"发送时间：%s\n", time.Now().Format("2006-01-02 15:04:05"))
	if err := h.mail.SendKind("test_mail", to, subject, body); err != nil {
		auditLog(c, h.auditSvc, "config", "config_mail_test", 0, `{"sent":false}`)
		pkg.Fail(c, http.StatusBadGateway, pkg.CodeInternalError, "测试邮件发送失败："+err.Error())
		return
	}
	auditLog(c, h.auditSvc, "config", "config_mail_test", 0, fmt.Sprintf(`{"sent":true,"to":%s}`, strconv.Quote(to)))
	pkg.Success(c, gin.H{"sent": true, "to": to})
}

type BatchUpdateConfigRequest struct {
	Configs []ConfigItem `json:"configs" binding:"required,min=1"`
}

type ConfigItem struct {
	ConfigKey   string `json:"config_key" binding:"required"`
	ConfigValue string `json:"config_value" binding:"required"`
	ValueType   string `json:"value_type"`
	Description string `json:"description"`
}

func (h *ConfigHandler) GetAll(c *gin.Context) {
	configs, err := h.svc.GetAll()
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to get configs")
		return
	}

	// P1-6: never return secret-ish values (passwords, API tokens, SMTP creds)
	// to the frontend. The keys stay visible so admins know the setting exists.
	for i := range configs {
		if isSensitiveConfigKey(configs[i].ConfigKey) && configs[i].ConfigValue != "" {
			configs[i].ConfigValue = configValueMask
		}
	}

	pkg.Success(c, configs)
}

// configValueMask replaces sensitive values in GetAll()'s response.
const configValueMask = "******"

// resolveConfigValue stops the mask from being written back as a real value.
// GetAll() shows ****** for secrets, so any round-trip — an operator touching
// that one field, or an API client PUTing a whole GetAll() snapshot back —
// would otherwise store the literal "******" over the real SMTP password. That
// failure is silent and unrecoverable (the original value is gone), so the mask
// is treated as "unchanged" for sensitive keys.
func resolveConfigValue(key, incoming, stored string) string {
	if incoming == configValueMask && isSensitiveConfigKey(key) {
		return stored
	}
	return incoming
}

func isSensitiveConfigKey(key string) bool {
	k := strings.ToLower(key)
	for _, part := range []string{"password", "secret", "token", "apikey", "api_key", "appkey", "app_key", "private"} {
		if strings.Contains(k, part) {
			return true
		}
	}
	return false
}

func (h *ConfigHandler) BatchUpdate(c *gin.Context) {
	var req BatchUpdateConfigRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "configs 数组不能为空")
		return
	}

	userID := c.GetUint64("user_id")

	// 强制管理员两步验证、高风险操作二次验证都是自锁型策略：开启前操作者本人
	// 必须先绑定动态口令，否则开启后自己也无法通过二次验证。
	enabling2FA := false
	enablingStepUp := false
	for _, item := range req.Configs {
		if !configValueTruthy(item.ConfigValue) {
			continue
		}
		switch item.ConfigKey {
		case service.KeyAdminRequire2FA:
			enabling2FA = true
		case service.KeyAdminStepUp:
			enablingStepUp = true
		}
	}
	if enabling2FA && !h.ensureOperatorHas2FA(c) {
		return
	}
	if enablingStepUp && !h.ensureOperatorHasTOTP(c, "请先为当前管理员账号绑定动态口令，再开启高风险操作二次验证") {
		return
	}

	// 部分更新语义：后台 UI 保存时通常只提交 key+value，未提交的
	// value_type / description / is_public 必须保留库中原值，
	// 否则一次保存就会把类型抹成 string、把描述抹空。
	existing, err := h.svc.GetAll()
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to load existing configs")
		return
	}
	cur := make(map[string]model.SystemConfig, len(existing))
	for _, e := range existing {
		cur[e.ConfigKey] = e
	}

	configs := make([]model.SystemConfig, 0, len(req.Configs))
	for _, item := range req.Configs {
		merged := model.SystemConfig{
			ConfigKey:   item.ConfigKey,
			ConfigValue: item.ConfigValue,
			ValueType:   item.ValueType,
			Description: item.Description,
		}
		if prev, ok := cur[item.ConfigKey]; ok {
			// 掩码回写保护：客户端把 GetAll() 的 ****** 原样提交回来时，保留库中真值。
			merged.ConfigValue = resolveConfigValue(item.ConfigKey, item.ConfigValue, prev.ConfigValue)
			if merged.ValueType == "" {
				merged.ValueType = prev.ValueType
			}
			if merged.Description == "" {
				merged.Description = prev.Description
			}
			merged.IsPublic = prev.IsPublic
		}
		if merged.ValueType == "" {
			merged.ValueType = "string"
		}
		configs = append(configs, merged)
	}

	// v1.34 SMS/registration cross-field guard. BatchUpdate saves many keys at
	// once, so validate the effective snapshot (existing rows overlaid with the
	// merged incoming values, with masked secrets already resolved to the
	// stored value) instead of each item in isolation. Otherwise an operator
	// could enable SMS with half a configuration or switch registration to
	// phone-only while SMS is disabled, leaving the public form unusable.
	snapshot := make(map[string]string, len(existing)+len(configs))
	for _, e := range existing {
		snapshot[e.ConfigKey] = e.ConfigValue
	}
	for _, cfg := range configs {
		snapshot[cfg.ConfigKey] = cfg.ConfigValue
	}
	if err := service.ValidateSMSConfigSnapshot(snapshot); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, err.Error())
		return
	}

	if err := h.svc.BatchUpdate(configs, userID); err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to update configs")
		return
	}

	// #25: 全局参数变更必须留痕。detail 只写被改的键名与数量，绝不写值——参数目录里
	// 含 SMTP 口令与各类密钥，写进审计表等于把密钥二次落盘到一个更宽可读的位置。
	auditLog(c, h.auditSvc, "config", "config_batch_update", 0, configChangeDetail(req.Configs))
	pkg.Success(c, nil)
}

// configChangeDetail records which keys an edit touched, never their values.
func configChangeDetail(items []ConfigItem) string {
	keys := make([]string, 0, len(items))
	for _, it := range items {
		keys = append(keys, it.ConfigKey)
	}
	encoded, err := json.Marshal(map[string]any{"count": len(items), "keys": keys})
	if err != nil {
		return ""
	}
	return string(encoded)
}

// ListHistory returns recent config changes for the change-log drawer. Sensitive
// values are masked exactly like GetAll, so a secret never leaks through history.
func (h *ConfigHandler) ListHistory(c *gin.Context) {
	limit := 50
	if raw := c.Query("limit"); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v > 0 {
			limit = v
		}
	}
	rows, err := h.svc.ListHistory(limit)
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to list config history")
		return
	}
	for i := range rows {
		if isSensitiveConfigKey(rows[i].ConfigKey) {
			if rows[i].OldValue != "" {
				rows[i].OldValue = configValueMask
			}
			if rows[i].NewValue != "" {
				rows[i].NewValue = configValueMask
			}
		}
	}
	pkg.Success(c, rows)
}

// RollbackHistory restores one config key to the old value of a history entry.
func (h *ConfigHandler) RollbackHistory(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid history id")
		return
	}
	userID := c.GetUint64("user_id")
	// 回滚到历史值同样可能把安全策略恢复为开启：先检查被恢复的前值。
	if finder, ok := h.svc.(interface {
		HistoryByID(uint64) (*model.SystemConfigHistory, error)
	}); ok {
		if entry, ferr := finder.HistoryByID(id); ferr == nil && entry != nil {
			if configValueTruthy(entry.OldValue) {
				switch entry.ConfigKey {
				case service.KeyAdminRequire2FA:
					if !h.ensureOperatorHas2FA(c) {
						return
					}
				case service.KeyAdminStepUp:
					if !h.ensureOperatorHasTOTP(c, "请先为当前管理员账号绑定动态口令，再开启高风险操作二次验证") {
						return
					}
				}
			}
			// v1.34: rollback is another write path into system_configs and must
			// not bypass the SMS/registration cross-field guard (for example
			// restoring phone-only mode after SMS was disabled, or restoring an
			// old public plain-HTTP SMS endpoint).
			if existing, gerr := h.svc.GetAll(); gerr == nil {
				snapshot := make(map[string]string, len(existing)+1)
				for _, e := range existing {
					snapshot[e.ConfigKey] = e.ConfigValue
				}
				snapshot[entry.ConfigKey] = entry.OldValue
				if verr := service.ValidateSMSConfigSnapshot(snapshot); verr != nil {
					pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, verr.Error())
					return
				}
			}
		}
	}
	cfg, err := h.svc.Rollback(id, userID)
	if err != nil {
		if errors.Is(err, service.ErrConfigHistoryNotFound) {
			pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, "配置历史记录不存在")
			return
		}
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "rollback failed")
		return
	}
	detail, _ := json.Marshal(map[string]any{"config_key": cfg.ConfigKey, "history_id": id})
	auditLog(c, h.auditSvc, "config", "config_rollback", 0, string(detail))
	pkg.Success(c, gin.H{"config_key": cfg.ConfigKey})
}
