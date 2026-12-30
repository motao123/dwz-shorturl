package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"dwz-admin/internal/pkg"
)

// NotificationChannelConfig is the per-type config of an alert notification
// channel (v1.38). JSON keys are the public API contract and must match the
// local alert gateway's channels schema.
type NotificationChannelConfig struct {
	URL          string            `json:"url,omitempty"`
	AtMobiles    []string          `json:"at_mobiles,omitempty"`
	AtAll        bool              `json:"at_all,omitempty"`
	BotToken     string            `json:"bot_token,omitempty"`
	ChatID       string            `json:"chat_id,omitempty"`
	TopicID      int               `json:"topic_id,omitempty"`
	AppToken     string            `json:"app_token,omitempty"`
	UIDs         []string          `json:"uids,omitempty"`
	TopicIDs     []string          `json:"topic_ids,omitempty"`
	Method       string            `json:"method,omitempty"`
	Headers      map[string]string `json:"headers,omitempty"`
	ContentType  string            `json:"content_type,omitempty"`
	BodyTemplate string            `json:"body_template,omitempty"`
}

// NotificationSender sends a test message for one saved channel config.
type NotificationSender interface {
	SendTest(ctx context.Context, channelType string, cfg NotificationChannelConfig, channelName string) error
}

type notificationTestMessage struct {
	Title    string
	BodyMD   string
	BodyText string
	Status   string
}

type httpNotificationSender struct {
	client       *http.Client
	telegramBase string
	wxpusherBase string
	now          func() time.Time
}

// NewNotificationSender builds the production sender. pkg.NewSafeHTTPClient
// blocks private/loopback/link-local dials and re-validates redirects, so an
// admin-configured custom webhook cannot become an SSRF probe.
func NewNotificationSender() NotificationSender {
	return &httpNotificationSender{
		client:       pkg.NewSafeHTTPClient(10 * time.Second),
		telegramBase: "https://api.telegram.org",
		wxpusherBase: "https://wxpusher.zjiecode.com",
		now:          time.Now,
	}
}

func buildNotificationTestMessage(channelName, channelType string, now time.Time) notificationTestMessage {
	title := "DWZ 通知测试：" + channelName
	bodyMD := fmt.Sprintf(
		"- **渠道**：%s（%s）\n  - **时间**：%s\n  - **说明**：这是一条来自 DWZ 短网址后台的通知测试消息。",
		channelName, channelType, now.Format("2006-01-02 15:04:05"),
	)
	bodyText := fmt.Sprintf(
		"- 渠道：%s（%s）\n  - 时间：%s\n  - 说明：这是一条来自 DWZ 短网址后台的通知测试消息。",
		channelName, channelType, now.Format("2006-01-02 15:04:05"),
	)
	return notificationTestMessage{Title: title, BodyMD: bodyMD, BodyText: bodyText, Status: "test"}
}

func clipNotifyText(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return string(runes[:limit-3]) + "..."
}

func jsonStringInner(s string) string {
	b, err := json.Marshal(s)
	if err != nil || len(b) < 2 {
		return ""
	}
	return string(b[1 : len(b)-1])
}

func (s *httpNotificationSender) postJSON(ctx context.Context, target string, payload interface{}) (int, []byte, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return 0, nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, strings.NewReader(string(body)))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json; charset=UTF-8")
	return s.do(req)
}

func (s *httpNotificationSender) do(req *http.Request) (int, []byte, error) {
	resp, err := s.client.Do(req)
	if err != nil {
		// url.Error includes the full request URL, which for Telegram embeds the
		// bot token and for custom webhooks may contain a secret path. Never let
		// that reach the API response, audit log or UI; return only the inner
		// transport error (DNS/dial/TLS/timeout) when available.
		var ue *url.Error
		if errors.As(err, &ue) && ue.Err != nil {
			return 0, nil, fmt.Errorf("请求发送失败：%s", ue.Err.Error())
		}
		return 0, nil, fmt.Errorf("请求发送失败")
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	return resp.StatusCode, raw, nil
}

func parseProviderJSON(status int, raw []byte) (map[string]interface{}, error) {
	if status < 200 || status >= 300 {
		msg := clipNotifyText(strings.TrimSpace(string(raw)), 160)
		if msg == "" {
			return nil, fmt.Errorf("HTTP %d", status)
		}
		return nil, fmt.Errorf("HTTP %d: %s", status, msg)
	}
	var data map[string]interface{}
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, fmt.Errorf("provider returned non-JSON response")
	}
	return data, nil
}

func providerNumber(data map[string]interface{}, key string) (float64, bool) {
	v, ok := data[key]
	if !ok {
		return 0, false
	}
	switch n := v.(type) {
	case float64:
		return n, true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	default:
		return 0, false
	}
}

func providerMessage(data map[string]interface{}, keys ...string) string {
	for _, key := range keys {
		if v, ok := data[key]; ok {
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				return s
			}
		}
	}
	return "provider error"
}

func (s *httpNotificationSender) SendTest(ctx context.Context, channelType string, cfg NotificationChannelConfig, channelName string) error {
	now := time.Now
	if s.now != nil {
		now = s.now
	}
	msg := buildNotificationTestMessage(channelName, channelType, now())

	switch channelType {
	case NotificationTypeWeCom:
		payload := map[string]interface{}{
			"msgtype": "markdown",
			"markdown": map[string]string{
				"content": "## " + msg.Title + "\n" + msg.BodyMD,
			},
		}
		status, raw, err := s.postJSON(ctx, cfg.URL, payload)
		if err != nil {
			return err
		}
		data, err := parseProviderJSON(status, raw)
		if err != nil {
			return err
		}
		if code, ok := providerNumber(data, "errcode"); !ok || code != 0 {
			return fmt.Errorf("企业微信返回错误：%s", providerMessage(data, "errmsg", "msg"))
		}
		return nil

	case NotificationTypeDingTalk:
		payload := map[string]interface{}{
			"msgtype": "markdown",
			"markdown": map[string]string{
				"title": msg.Title,
				"text":  "### " + msg.Title + "\n\n" + msg.BodyMD,
			},
		}
		at := map[string]interface{}{}
		if len(cfg.AtMobiles) > 0 {
			at["atMobiles"] = cfg.AtMobiles
		}
		if cfg.AtAll {
			at["isAtAll"] = true
		} else if len(at) > 0 {
			at["isAtAll"] = false
		}
		if len(at) > 0 {
			payload["at"] = at
		}
		status, raw, err := s.postJSON(ctx, cfg.URL, payload)
		if err != nil {
			return err
		}
		data, err := parseProviderJSON(status, raw)
		if err != nil {
			return err
		}
		if code, ok := providerNumber(data, "errcode"); !ok || code != 0 {
			return fmt.Errorf("钉钉返回错误：%s", providerMessage(data, "errmsg", "msg"))
		}
		return nil

	case NotificationTypeFeishu:
		content := msg.BodyMD
		if cfg.AtAll {
			content += "\n<at id=all></at>"
		}
		payload := map[string]interface{}{
			"msg_type": "interactive",
			"card": map[string]interface{}{
				"schema": "2.0",
				"config": map[string]interface{}{
					"update_multi": true,
					"style": map[string]interface{}{
						"text_size": map[string]interface{}{
							"normal_v2": map[string]string{"default": "normal", "pc": "normal", "mobile": "heading"},
						},
					},
				},
				"header": map[string]interface{}{
					"title":    map[string]string{"tag": "plain_text", "content": msg.Title},
					"subtitle": map[string]string{"tag": "plain_text", "content": ""},
					"template": "blue",
					"padding":  "12px 12px 12px 12px",
				},
				"body": map[string]interface{}{
					"direction": "vertical",
					"padding":   "12px 12px 12px 12px",
					"elements": []interface{}{
						map[string]interface{}{
							"tag":        "markdown",
							"content":    content,
							"text_align": "left",
							"text_size":  "normal_v2",
							"margin":     "0px 0px 0px 0px",
						},
					},
				},
			},
		}
		status, raw, err := s.postJSON(ctx, cfg.URL, payload)
		if err != nil {
			return err
		}
		data, err := parseProviderJSON(status, raw)
		if err != nil {
			return err
		}
		code, hasCode := providerNumber(data, "code")
		statusCode, hasStatus := providerNumber(data, "StatusCode")
		if !(hasCode && code == 0) && !(hasStatus && statusCode == 0) {
			return fmt.Errorf("飞书返回错误：%s", providerMessage(data, "msg", "StatusMessage", "message"))
		}
		return nil

	case NotificationTypeTelegram:
		text := "<b>" + html.EscapeString(msg.Title) + "</b>\n" + html.EscapeString(msg.BodyText)
		payload := map[string]interface{}{
			"chat_id":                  cfg.ChatID,
			"text":                     text,
			"parse_mode":               "HTML",
			"disable_web_page_preview": true,
		}
		if cfg.TopicID > 0 {
			payload["message_thread_id"] = cfg.TopicID
		}
		target := strings.TrimRight(s.telegramBase, "/") + "/bot" + cfg.BotToken + "/sendMessage"
		status, raw, err := s.postJSON(ctx, target, payload)
		if err != nil {
			return err
		}
		data, err := parseProviderJSON(status, raw)
		if err != nil {
			return err
		}
		ok, _ := data["ok"].(bool)
		if !ok {
			return fmt.Errorf("通知发送失败（Telegram）：%s", providerMessage(data, "description", "message"))
		}
		return nil

	case NotificationTypeWxPusher:
		payload := map[string]interface{}{
			"appToken":    cfg.AppToken,
			"content":     msg.BodyMD,
			"summary":     clipNotifyText(msg.Title, 20),
			"contentType": 3,
			"uids":        cfg.UIDs,
			"topicIds":    cfg.TopicIDs,
		}
		target := strings.TrimRight(s.wxpusherBase, "/") + "/api/send/message"
		status, raw, err := s.postJSON(ctx, target, payload)
		if err != nil {
			return err
		}
		data, err := parseProviderJSON(status, raw)
		if err != nil {
			return err
		}
		ok, _ := data["success"].(bool)
		code, hasCode := providerNumber(data, "code")
		if !ok && !(hasCode && code == 1000) {
			return fmt.Errorf("通知发送失败（WxPusher）：%s", providerMessage(data, "msg", "message"))
		}
		return nil

	case NotificationTypeWebhook:
		return s.sendCustomWebhook(ctx, cfg, msg)

	default:
		return fmt.Errorf("unsupported notification channel type")
	}
}

func (s *httpNotificationSender) sendCustomWebhook(ctx context.Context, cfg NotificationChannelConfig, msg notificationTestMessage) error {
	method := strings.ToUpper(strings.TrimSpace(cfg.Method))
	if method == "" {
		method = http.MethodPost
	}
	headers := map[string]string{}
	for k, v := range cfg.Headers {
		headers[k] = v
	}
	target := cfg.URL
	var bodyReader io.Reader
	var contentType string

	if method == http.MethodGet {
		u, err := url.Parse(target)
		if err != nil {
			return err
		}
		q := u.Query()
		q.Set("title", msg.Title)
		q.Set("content", msg.BodyMD)
		q.Set("status", msg.Status)
		u.RawQuery = q.Encode()
		target = u.String()
	} else {
		var bodyStr string
		if cfg.BodyTemplate != "" {
			bodyStr = strings.NewReplacer(
				"{title}", jsonStringInner(msg.Title),
				"{content}", jsonStringInner(msg.BodyMD),
				"{status}", jsonStringInner(msg.Status),
			).Replace(cfg.BodyTemplate)
		} else {
			raw, err := json.Marshal(map[string]interface{}{
				"title":   msg.Title,
				"content": msg.BodyMD,
				"text":    msg.BodyText,
				"status":  msg.Status,
				"test":    true,
			})
			if err != nil {
				return err
			}
			bodyStr = string(raw)
		}
		bodyReader = strings.NewReader(bodyStr)
		contentType = strings.TrimSpace(cfg.ContentType)
		if contentType == "" {
			contentType = "application/json"
		}
		headers["Content-Type"] = contentType
	}
	req, err := http.NewRequestWithContext(ctx, method, target, bodyReader)
	if err != nil {
		return err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	status, raw, err := s.do(req)
	if err != nil {
		return err
	}
	if status < 200 || status >= 300 {
		snippet := clipNotifyText(strings.TrimSpace(string(raw)), 160)
		if snippet != "" {
			return fmt.Errorf("HTTP %d: %s", status, snippet)
		}
		return fmt.Errorf("HTTP %d", status)
	}
	return nil
}
