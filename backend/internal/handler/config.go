package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"dwz-admin/internal/model"
	"dwz-admin/internal/pkg"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
)

type ConfigHandler struct {
	svc      service.ConfigService
	auditSvc service.AuditService
}

func NewConfigHandler(svc service.ConfigService, auditSvc service.AuditService) *ConfigHandler {
	return &ConfigHandler{svc: svc, auditSvc: auditSvc}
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
