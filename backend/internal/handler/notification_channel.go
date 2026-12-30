package handler

import (
	"crypto/subtle"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"dwz-admin/internal/pkg"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
)

const (
	notificationTestMaxPerWindow = 10
	notificationTestWindow       = 10 * time.Minute
)

// NotificationChannelHandler exposes the admin "通知设置" API (v1.38): CRUD
// over outbound alert notification channels, saved-channel test sends, and the
// bearer-token protected config pull used by the local alert gateway.
type NotificationChannelHandler struct {
	svc          service.NotificationChannelService
	auditSvc     service.AuditService
	limiter      *pkg.RateLimiter
	gatewayToken string
}

func NewNotificationChannelHandler(svc service.NotificationChannelService, auditSvc service.AuditService) *NotificationChannelHandler {
	return &NotificationChannelHandler{svc: svc, auditSvc: auditSvc}
}

func (h *NotificationChannelHandler) WithLimiter(rl *pkg.RateLimiter) *NotificationChannelHandler {
	h.limiter = rl
	return h
}

// WithGatewayToken wires the bearer token derived from jwt.member_secret.
func (h *NotificationChannelHandler) WithGatewayToken(token string) *NotificationChannelHandler {
	h.gatewayToken = token
	return h
}

type notificationChannelRequest struct {
	Name    string                            `json:"name"`
	Type    string                            `json:"type"`
	Enabled *bool                             `json:"enabled"`
	Config  service.NotificationChannelConfig `json:"config"`
}

type notificationChannelTestResponse struct {
	Sent bool `json:"sent"`
}

func (h *NotificationChannelHandler) List(c *gin.Context) {
	channels, err := h.svc.List()
	if err != nil {
		if errors.Is(err, service.ErrNotificationChannelConfigDecrypt) {
			pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, service.ErrNotificationChannelConfigDecrypt.Error())
			return
		}
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "加载通知渠道失败")
		return
	}
	pkg.Success(c, channels)
}

func (h *NotificationChannelHandler) Create(c *gin.Context) {
	var req notificationChannelRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "请求格式不正确")
		return
	}
	channel, err := h.svc.Create(service.NotificationChannelInput{
		Name:    req.Name,
		Type:    req.Type,
		Enabled: req.Enabled,
		Config:  req.Config,
	})
	if err != nil {
		h.failChannel(c, err, http.StatusInternalServerError, "保存通知渠道失败：")
		return
	}
	auditLog(c, h.auditSvc, "notification_channel", "notification_channel_create", channel.ID,
		`{"name":`+strconv.Quote(channel.Name)+`,"type":`+strconv.Quote(channel.Type)+`}`)
	pkg.Success(c, channel)
}

func (h *NotificationChannelHandler) Update(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid id")
		return
	}
	var req notificationChannelRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "请求格式不正确")
		return
	}
	channel, err := h.svc.Update(id, service.NotificationChannelInput{
		Name:    req.Name,
		Type:    req.Type,
		Enabled: req.Enabled,
		Config:  req.Config,
	})
	if err != nil {
		h.failChannel(c, err, http.StatusInternalServerError, "保存通知渠道失败：")
		return
	}
	auditLog(c, h.auditSvc, "notification_channel", "notification_channel_update", channel.ID,
		`{"name":`+strconv.Quote(channel.Name)+`,"type":`+strconv.Quote(channel.Type)+`,"enabled":`+strconv.FormatBool(channel.Enabled)+`}`)
	pkg.Success(c, channel)
}

func (h *NotificationChannelHandler) Delete(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid id")
		return
	}
	if err := h.svc.Delete(id); err != nil {
		h.failChannel(c, err, http.StatusInternalServerError, "删除通知渠道失败：")
		return
	}
	auditLog(c, h.auditSvc, "notification_channel", "notification_channel_delete", id, "")
	pkg.Success(c, nil)
}

func (h *NotificationChannelHandler) Test(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid id")
		return
	}
	userID := c.GetUint64("user_id")
	if h.limiter != nil {
		ok, lerr := h.limiter.Allow(c.Request.Context(), "notifytest:"+strconv.FormatUint(userID, 10), notificationTestMaxPerWindow, notificationTestWindow)
		if lerr != nil {
			pkg.Fail(c, http.StatusServiceUnavailable, pkg.CodeInternalError, "限流服务暂不可用，请稍后再试")
			return
		}
		if !ok {
			pkg.Fail(c, http.StatusTooManyRequests, pkg.CodeRateLimit, "测试发送过于频繁，请稍后再试")
			return
		}
	}
	if err := h.svc.Test(c.Request.Context(), id); err != nil {
		auditLog(c, h.auditSvc, "notification_channel", "notification_channel_test", id, `{"sent":false}`)
		h.failChannel(c, err, http.StatusBadGateway, "测试发送失败：")
		return
	}
	auditLog(c, h.auditSvc, "notification_channel", "notification_channel_test", id, `{"sent":true}`)
	pkg.Success(c, notificationChannelTestResponse{Sent: true})
}

// GatewayConfig returns enabled channel configs with secrets decrypted for the
// local Alertmanager gateway. It is mounted outside the admin auth group and
// authenticated with a long random token derived from jwt.member_secret.
func (h *NotificationChannelHandler) GatewayConfig(c *gin.Context) {
	provided := ""
	auth := strings.TrimSpace(c.GetHeader("Authorization"))
	if len(auth) > 7 && strings.EqualFold(auth[:7], "Bearer ") {
		provided = strings.TrimSpace(auth[7:])
	}
	if h.gatewayToken == "" || provided == "" || subtle.ConstantTimeCompare([]byte(provided), []byte(h.gatewayToken)) != 1 {
		pkg.Fail(c, http.StatusUnauthorized, pkg.CodeUnauthorized, "invalid gateway token")
		return
	}
	channels, err := h.svc.EnabledChannels()
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "加载告警通知渠道失败")
		return
	}
	pkg.Success(c, gin.H{"channels": channels})
}

// GatewayToken lets a config admin retrieve the local gateway bearer token
// after authenticating with a normal admin session. Used by ops to configure
// alert_gateway.env; it is never exposed without configs.update permission.
func (h *NotificationChannelHandler) GatewayToken(c *gin.Context) {
	if h.gatewayToken == "" {
		pkg.Fail(c, http.StatusServiceUnavailable, pkg.CodeInternalError, "告警网关令牌未配置")
		return
	}
	pkg.Success(c, gin.H{"token": h.gatewayToken, "config_path": "/admin/api/notification-channels/gateway-config"})
}

func (h *NotificationChannelHandler) failChannel(c *gin.Context, err error, fallbackStatus int, fallbackPrefix string) {
	var ve *service.NotificationValidationError
	switch {
	case errors.As(err, &ve):
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, ve.Message)
	case errors.Is(err, service.ErrNotificationChannelNotFound):
		pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, service.ErrNotificationChannelNotFound.Error())
	case errors.Is(err, service.ErrNotificationChannelTypeImmutable):
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, service.ErrNotificationChannelTypeImmutable.Error())
	case errors.Is(err, service.ErrNotificationChannelConfigDecrypt):
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, service.ErrNotificationChannelConfigDecrypt.Error())
	default:
		pkg.Fail(c, fallbackStatus, pkg.CodeInternalError, fallbackPrefix+err.Error())
	}
}
