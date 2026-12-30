package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"dwz-admin/internal/model"
	"dwz-admin/internal/pkg"
	"dwz-admin/internal/repository"

	"gorm.io/gorm"
)

const (
	NotificationTypeWeCom    = "wecom"
	NotificationTypeDingTalk = "dingtalk"
	NotificationTypeFeishu   = "feishu"
	NotificationTypeTelegram = "telegram"
	NotificationTypeWxPusher = "wxpusher"
	NotificationTypeWebhook  = "webhook"

	// NotificationSecretMask is returned in place of saved secrets by the admin
	// API. On update the literal mask (or an empty value for a secret field)
	// means "keep the stored value", mirroring the system-config mask contract.
	NotificationSecretMask = "******"

	notificationConfigMaxBytes = 16 * 1024
	notificationURLMaxLen      = 2048
)

var (
	ErrNotificationChannelNotFound      = errors.New("通知渠道不存在")
	ErrNotificationChannelTypeImmutable = errors.New("通知渠道类型创建后不可修改，请新建渠道")
	ErrNotificationChannelConfigDecrypt = errors.New("通知渠道配置无法解密（jwt.member_secret 变更或密文损坏）")
)

// NotificationValidationError is a user-correctable config error (HTTP 400).
type NotificationValidationError struct {
	Message string
}

func (e *NotificationValidationError) Error() string { return e.Message }

func invalidNotification(format string, args ...interface{}) error {
	return &NotificationValidationError{Message: fmt.Sprintf(format, args...)}
}

type NotificationChannelInput struct {
	Name    string
	Type    string
	Enabled *bool
	Config  NotificationChannelConfig
}

type NotificationChannelDTO struct {
	ID        uint64                    `json:"id"`
	Name      string                    `json:"name"`
	Type      string                    `json:"type"`
	Enabled   bool                      `json:"enabled"`
	Config    NotificationChannelConfig `json:"config"`
	CreatedAt time.Time                 `json:"created_at"`
	UpdatedAt time.Time                 `json:"updated_at"`
}

// NotificationChannelDispatch is the decrypted gateway-facing representation.
// It is only returned from the bearer-token protected gateway-config endpoint.
type NotificationChannelDispatch struct {
	ID     uint64                    `json:"id"`
	Name   string                    `json:"name"`
	Type   string                    `json:"type"`
	Config NotificationChannelConfig `json:"config"`
}

type NotificationChannelService interface {
	List() ([]NotificationChannelDTO, error)
	Create(input NotificationChannelInput) (*NotificationChannelDTO, error)
	Update(id uint64, input NotificationChannelInput) (*NotificationChannelDTO, error)
	Delete(id uint64) error
	Test(ctx context.Context, id uint64) error
	EnabledChannels() ([]NotificationChannelDispatch, error)
}

type notificationChannelService struct {
	repo         repository.NotificationChannelRepo
	memberSecret string
	sender       NotificationSender
}

func NewNotificationChannelService(repo repository.NotificationChannelRepo, memberSecret string, sender NotificationSender) NotificationChannelService {
	if sender == nil {
		sender = NewNotificationSender()
	}
	return &notificationChannelService{repo: repo, memberSecret: memberSecret, sender: sender}
}

func (s *notificationChannelService) List() ([]NotificationChannelDTO, error) {
	rows, err := s.repo.List()
	if err != nil {
		return nil, err
	}
	out := make([]NotificationChannelDTO, 0, len(rows))
	for i := range rows {
		cfg, err := s.decodeRow(&rows[i])
		if err != nil {
			return nil, fmt.Errorf("channel %d: %w", rows[i].ID, ErrNotificationChannelConfigDecrypt)
		}
		out = append(out, dtoFromModel(&rows[i], maskNotificationConfig(rows[i].Type, cfg)))
	}
	return out, nil
}

func (s *notificationChannelService) Create(input NotificationChannelInput) (*NotificationChannelDTO, error) {
	name, err := validateNotificationName(input.Name)
	if err != nil {
		return nil, err
	}
	typ := strings.ToLower(strings.TrimSpace(input.Type))
	if !validNotificationType(typ) {
		return nil, invalidNotification("不支持的通知渠道类型")
	}
	cfg, err := validateNotificationConfig(typ, input.Config)
	if err != nil {
		return nil, err
	}
	encoded, err := s.encodeConfig(cfg)
	if err != nil {
		return nil, fmt.Errorf("通知渠道配置加密失败")
	}
	enabled := true
	if input.Enabled != nil {
		enabled = *input.Enabled
	}
	row := &model.NotificationChannel{Name: name, Type: typ, Enabled: enabled, ConfigEnc: encoded}
	if err := s.repo.Create(row); err != nil {
		return nil, err
	}
	dto := dtoFromModel(row, maskNotificationConfig(typ, cfg))
	return &dto, nil
}

func (s *notificationChannelService) Update(id uint64, input NotificationChannelInput) (*NotificationChannelDTO, error) {
	row, err := s.repo.FindByID(id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotificationChannelNotFound
		}
		return nil, err
	}
	typ := strings.ToLower(strings.TrimSpace(input.Type))
	if typ == "" {
		typ = row.Type
	}
	if typ != row.Type {
		return nil, ErrNotificationChannelTypeImmutable
	}
	name, err := validateNotificationName(input.Name)
	if err != nil {
		return nil, err
	}
	previous, err := s.decodeRow(row)
	if err != nil {
		return nil, ErrNotificationChannelConfigDecrypt
	}
	merged := mergeNotificationSecrets(typ, previous, input.Config)
	cfg, err := validateNotificationConfig(typ, merged)
	if err != nil {
		return nil, err
	}
	encoded, err := s.encodeConfig(cfg)
	if err != nil {
		return nil, fmt.Errorf("通知渠道配置加密失败")
	}
	enabled := row.Enabled
	if input.Enabled != nil {
		enabled = *input.Enabled
	}
	row.Name = name
	row.Type = typ
	row.Enabled = enabled
	row.ConfigEnc = encoded
	if err := s.repo.Update(row); err != nil {
		return nil, err
	}
	updated, err := s.repo.FindByID(id)
	if err != nil {
		updated = row
	}
	dto := dtoFromModel(updated, maskNotificationConfig(typ, cfg))
	return &dto, nil
}

func (s *notificationChannelService) Delete(id uint64) error {
	if _, err := s.repo.FindByID(id); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrNotificationChannelNotFound
		}
		return err
	}
	return s.repo.Delete(id)
}

func (s *notificationChannelService) Test(ctx context.Context, id uint64) error {
	row, err := s.repo.FindByID(id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrNotificationChannelNotFound
		}
		return err
	}
	cfg, err := s.decodeRow(row)
	if err != nil {
		return ErrNotificationChannelConfigDecrypt
	}
	return s.sender.SendTest(ctx, row.Type, cfg, row.Name)
}

func (s *notificationChannelService) EnabledChannels() ([]NotificationChannelDispatch, error) {
	rows, err := s.repo.List()
	if err != nil {
		return nil, err
	}
	out := make([]NotificationChannelDispatch, 0, len(rows))
	for i := range rows {
		if !rows[i].Enabled {
			continue
		}
		cfg, err := s.decodeRow(&rows[i])
		if err != nil {
			return nil, fmt.Errorf("channel %d: %w", rows[i].ID, ErrNotificationChannelConfigDecrypt)
		}
		out = append(out, NotificationChannelDispatch{ID: rows[i].ID, Name: rows[i].Name, Type: rows[i].Type, Config: cfg})
	}
	return out, nil
}

func (s *notificationChannelService) encodeConfig(cfg NotificationChannelConfig) (string, error) {
	raw, err := json.Marshal(cfg)
	if err != nil {
		return "", err
	}
	return pkg.NotifyConfigEncrypt(string(raw), s.memberSecret)
}

func (s *notificationChannelService) decodeRow(row *model.NotificationChannel) (NotificationChannelConfig, error) {
	plain, err := pkg.NotifyConfigDecrypt(row.ConfigEnc, s.memberSecret)
	if err != nil {
		return NotificationChannelConfig{}, err
	}
	var cfg NotificationChannelConfig
	if err := json.Unmarshal([]byte(plain), &cfg); err != nil {
		return NotificationChannelConfig{}, err
	}
	return cfg, nil
}

func dtoFromModel(row *model.NotificationChannel, cfg NotificationChannelConfig) NotificationChannelDTO {
	return NotificationChannelDTO{
		ID:        row.ID,
		Name:      row.Name,
		Type:      row.Type,
		Enabled:   row.Enabled,
		Config:    cfg,
		CreatedAt: row.CreatedAt,
		UpdatedAt: row.UpdatedAt,
	}
}

func validNotificationType(typ string) bool {
	switch typ {
	case NotificationTypeWeCom, NotificationTypeDingTalk, NotificationTypeFeishu,
		NotificationTypeTelegram, NotificationTypeWxPusher, NotificationTypeWebhook:
		return true
	}
	return false
}

func notificationTypeLabel(typ string) string {
	switch typ {
	case NotificationTypeWeCom:
		return "企业微信"
	case NotificationTypeDingTalk:
		return "钉钉"
	case NotificationTypeFeishu:
		return "飞书"
	case NotificationTypeTelegram:
		return "Telegram"
	case NotificationTypeWxPusher:
		return "WxPusher"
	case NotificationTypeWebhook:
		return "自定义 Webhook"
	}
	return typ
}

func validateNotificationName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", invalidNotification("请填写渠道名称")
	}
	if utf8.RuneCountInString(name) > 64 {
		return "", invalidNotification("渠道名称不能超过 64 个字符")
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return "", invalidNotification("渠道名称包含非法字符")
		}
	}
	return name, nil
}

func keepSecretValue(incoming, stored string) string {
	incoming = strings.TrimSpace(incoming)
	if incoming == "" || incoming == NotificationSecretMask {
		return stored
	}
	return incoming
}

func cleanStringList(items []string, maxItems int, maxLen int, label string) ([]string, error) {
	out := make([]string, 0, len(items))
	seen := map[string]bool{}
	for _, raw := range items {
		item := strings.TrimSpace(raw)
		if item == "" || seen[item] {
			continue
		}
		if len([]rune(item)) > maxLen {
			return nil, invalidNotification("%s 单项不能超过 %d 个字符", label, maxLen)
		}
		seen[item] = true
		out = append(out, item)
	}
	if maxItems > 0 && len(out) > maxItems {
		return nil, invalidNotification("%s 最多填写 %d 项", label, maxItems)
	}
	return out, nil
}

var (
	telegramTokenRe = regexp.MustCompile(`^[A-Za-z0-9:_-]{10,200}$`)
	chatIDRe        = regexp.MustCompile(`^[@A-Za-z0-9_-]{1,64}$`)
	appTokenRe      = regexp.MustCompile(`^[A-Za-z0-9_-]{6,128}$`)
	headerNameRe    = regexp.MustCompile("^[A-Za-z0-9!#$%&'*+.^_`|~-]{1,128}$")
)

func isSensitiveHeaderName(name string) bool {
	k := strings.ToLower(strings.TrimSpace(name))
	for _, part := range []string{"authorization", "cookie", "token", "secret", "password", "api-key", "apikey", "credential"} {
		if strings.Contains(k, part) {
			return true
		}
	}
	return false
}

func maskedHeaders(headers map[string]string) map[string]string {
	if headers == nil {
		return nil
	}
	out := make(map[string]string, len(headers))
	for k, v := range headers {
		if v != "" && isSensitiveHeaderName(k) {
			out[k] = NotificationSecretMask
		} else {
			out[k] = v
		}
	}
	return out
}

func maskNotificationConfig(typ string, cfg NotificationChannelConfig) NotificationChannelConfig {
	out := cfg
	switch typ {
	case NotificationTypeWeCom, NotificationTypeDingTalk, NotificationTypeFeishu:
		if out.URL != "" {
			out.URL = NotificationSecretMask
		}
	case NotificationTypeTelegram:
		if out.BotToken != "" {
			out.BotToken = NotificationSecretMask
		}
	case NotificationTypeWxPusher:
		if out.AppToken != "" {
			out.AppToken = NotificationSecretMask
		}
	case NotificationTypeWebhook:
		if out.URL != "" {
			out.URL = NotificationSecretMask
		}
		out.Headers = maskedHeaders(out.Headers)
	}
	return out
}

func mergeNotificationSecrets(typ string, previous, incoming NotificationChannelConfig) NotificationChannelConfig {
	out := incoming
	switch typ {
	case NotificationTypeWeCom, NotificationTypeDingTalk, NotificationTypeFeishu:
		out.URL = keepSecretValue(incoming.URL, previous.URL)
	case NotificationTypeTelegram:
		out.BotToken = keepSecretValue(incoming.BotToken, previous.BotToken)
	case NotificationTypeWxPusher:
		out.AppToken = keepSecretValue(incoming.AppToken, previous.AppToken)
	case NotificationTypeWebhook:
		out.URL = keepSecretValue(incoming.URL, previous.URL)
		if incoming.Headers != nil {
			merged := make(map[string]string, len(incoming.Headers))
			for key, val := range incoming.Headers {
				k := strings.TrimSpace(key)
				if k == "" {
					continue
				}
				v := strings.TrimSpace(val)
				if v == NotificationSecretMask {
					if old, ok := previous.Headers[k]; ok {
						v = old
					}
				}
				merged[k] = v
			}
			out.Headers = merged
		}
	}
	return out
}

func validateRobotURL(raw, typ string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", invalidNotification("请填写%s Webhook 地址", notificationTypeLabel(typ))
	}
	if len(raw) > notificationURLMaxLen {
		return "", invalidNotification("Webhook 地址过长")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil {
		return "", invalidNotification("Webhook 地址格式不正确")
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return "", invalidNotification("%s Webhook 地址必须使用 HTTPS", notificationTypeLabel(typ))
	}
	host := strings.ToLower(u.Hostname())
	allowed := false
	switch typ {
	case NotificationTypeWeCom:
		allowed = host == "qyapi.weixin.qq.com"
	case NotificationTypeDingTalk:
		allowed = host == "oapi.dingtalk.com"
	case NotificationTypeFeishu:
		allowed = host == "open.feishu.cn" || host == "open.larksuite.com"
	}
	if !allowed {
		return "", invalidNotification("%s Webhook 地址域名不在允许范围", notificationTypeLabel(typ))
	}
	return raw, nil
}

func validateCustomWebhookURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", invalidNotification("请填写 Webhook 地址")
	}
	if len(raw) > notificationURLMaxLen {
		return "", invalidNotification("Webhook 地址过长")
	}
	if strings.ContainsAny(raw, "\r\n\t ") {
		return "", invalidNotification("Webhook 地址包含空白或控制字符")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil {
		return "", invalidNotification("Webhook 地址格式不正确")
	}
	if !strings.EqualFold(u.Scheme, "https") && !strings.EqualFold(u.Scheme, "http") {
		return "", invalidNotification("Webhook 地址仅支持 http/https")
	}
	return raw, nil
}

// validateNotificationConfig trims, canonicalizes and validates one channel's
// config. Only fields relevant to the selected type are persisted.
func validateNotificationConfig(typ string, cfg NotificationChannelConfig) (NotificationChannelConfig, error) {
	var out NotificationChannelConfig
	switch typ {
	case NotificationTypeWeCom:
		u, err := validateRobotURL(cfg.URL, typ)
		if err != nil {
			return out, err
		}
		out.URL = u

	case NotificationTypeDingTalk:
		u, err := validateRobotURL(cfg.URL, typ)
		if err != nil {
			return out, err
		}
		mobiles, err := cleanStringList(cfg.AtMobiles, 20, 32, "@手机号")
		if err != nil {
			return out, err
		}
		for _, mobile := range mobiles {
			if strings.ContainsAny(mobile, " \t\r\n") {
				return out, invalidNotification("钉钉 @手机号格式不正确")
			}
		}
		out.URL = u
		out.AtMobiles = mobiles
		out.AtAll = cfg.AtAll

	case NotificationTypeFeishu:
		u, err := validateRobotURL(cfg.URL, typ)
		if err != nil {
			return out, err
		}
		out.URL = u
		out.AtAll = cfg.AtAll

	case NotificationTypeTelegram:
		token := strings.TrimSpace(cfg.BotToken)
		if token == "" {
			return out, invalidNotification("请填写 Telegram Bot Token")
		}
		if !telegramTokenRe.MatchString(token) {
			return out, invalidNotification("Telegram Bot Token 格式不正确")
		}
		chatID := strings.TrimSpace(cfg.ChatID)
		if chatID == "" {
			return out, invalidNotification("请填写 Telegram Chat ID")
		}
		if !chatIDRe.MatchString(chatID) {
			return out, invalidNotification("Telegram Chat ID 格式不正确")
		}
		if cfg.TopicID < 0 {
			return out, invalidNotification("Telegram Topic ID 不能为负数")
		}
		out.BotToken = token
		out.ChatID = chatID
		out.TopicID = cfg.TopicID

	case NotificationTypeWxPusher:
		token := strings.TrimSpace(cfg.AppToken)
		if token == "" {
			return out, invalidNotification("请填写 WxPusher AppToken")
		}
		if !appTokenRe.MatchString(token) {
			return out, invalidNotification("WxPusher AppToken 格式不正确")
		}
		uids, err := cleanStringList(cfg.UIDs, 100, 64, "WxPusher UID")
		if err != nil {
			return out, err
		}
		topicIDs, err := cleanStringList(cfg.TopicIDs, 100, 64, "WxPusher Topic ID")
		if err != nil {
			return out, err
		}
		if len(uids) == 0 && len(topicIDs) == 0 {
			return out, invalidNotification("请至少填写一个 WxPusher UID 或 Topic ID")
		}
		out.AppToken = token
		out.UIDs = uids
		out.TopicIDs = topicIDs

	case NotificationTypeWebhook:
		u, err := validateCustomWebhookURL(cfg.URL)
		if err != nil {
			return out, err
		}
		method := strings.ToUpper(strings.TrimSpace(cfg.Method))
		if method == "" {
			method = "POST"
		}
		switch method {
		case "POST", "PUT", "GET":
		default:
			return out, invalidNotification("Webhook 请求方式仅支持 POST / PUT / GET")
		}
		contentType := strings.TrimSpace(cfg.ContentType)
		if contentType == "" {
			contentType = "application/json"
		}
		if len(contentType) > 128 || strings.ContainsAny(contentType, "\r\n") {
			return out, invalidNotification("Content-Type 格式不正确")
		}
		if len(cfg.BodyTemplate) > 8192 {
			return out, invalidNotification("请求体模板不能超过 8192 个字符")
		}
		headers := map[string]string{}
		for key, val := range cfg.Headers {
			k := strings.TrimSpace(key)
			if k == "" {
				continue
			}
			if !headerNameRe.MatchString(k) {
				return out, invalidNotification("请求头名称格式不正确：%s", k)
			}
			if strings.ContainsAny(val, "\r\n") {
				return out, invalidNotification("请求头 %s 的值不能包含换行", k)
			}
			if len(val) > 2048 {
				return out, invalidNotification("请求头 %s 的值过长", k)
			}
			lower := strings.ToLower(k)
			if lower == "host" || lower == "content-length" || lower == "transfer-encoding" || lower == "connection" {
				return out, invalidNotification("不允许自定义请求头 %s", k)
			}
			headers[k] = strings.TrimSpace(val)
		}
		if len(headers) > 50 {
			return out, invalidNotification("请求头最多 50 个")
		}
		out.URL = u
		out.Method = method
		out.ContentType = contentType
		out.Headers = headers
		out.BodyTemplate = cfg.BodyTemplate

	default:
		return out, invalidNotification("不支持的通知渠道类型")
	}
	return out, nil
}

// NotificationChannelTypeLabel exposes a human label for logs/tests.
func NotificationChannelTypeLabel(typ string) string { return notificationTypeLabel(typ) }
