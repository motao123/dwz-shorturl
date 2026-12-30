package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"dwz-admin/internal/pkg"
)

type capturedNotificationRequest struct {
	Method string
	Path   string
	Query  string
	Header http.Header
	Body   string
}

func newNotifyTestSender(t *testing.T, respond func(w http.ResponseWriter, r *http.Request)) (*httpNotificationSender, *[]capturedNotificationRequest, string) {
	t.Helper()
	var mu sync.Mutex
	var captured []capturedNotificationRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		captured = append(captured, capturedNotificationRequest{
			Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Header: r.Header.Clone(), Body: string(raw),
		})
		mu.Unlock()
		respond(w, r)
	}))
	t.Cleanup(srv.Close)
	sender := &httpNotificationSender{
		client:       srv.Client(),
		telegramBase: srv.URL,
		wxpusherBase: srv.URL,
		now:          func() time.Time { return time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC) },
	}
	return sender, &captured, srv.URL
}

func notifyJSONResponse(body string) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, body)
	}
}

func TestNotificationSenderWeComDingTalkFeishu(t *testing.T) {
	t.Run("wecom", func(t *testing.T) {
		sender, captured, base := newNotifyTestSender(t, notifyJSONResponse(`{"errcode":0,"errmsg":"ok"}`))
		err := sender.SendTest(context.Background(), NotificationTypeWeCom, NotificationChannelConfig{URL: base + "/cgi-bin/webhook/send?key=abc"}, "运维群")
		if err != nil {
			t.Fatalf("send: %v", err)
		}
		req := (*captured)[0]
		if req.Method != http.MethodPost || !strings.HasPrefix(req.Header.Get("Content-Type"), "application/json") {
			t.Fatalf("unexpected request: %+v", req)
		}
		var payload map[string]interface{}
		if err := json.Unmarshal([]byte(req.Body), &payload); err != nil {
			t.Fatalf("payload: %v", err)
		}
		if payload["msgtype"] != "markdown" || !strings.Contains(req.Body, "DWZ 通知测试：运维群") {
			t.Fatalf("unexpected payload: %s", req.Body)
		}
	})
	t.Run("dingtalk at fields", func(t *testing.T) {
		sender, captured, base := newNotifyTestSender(t, notifyJSONResponse(`{"errcode":0,"errmsg":"ok"}`))
		cfg := NotificationChannelConfig{URL: base + "/robot/send?access_token=x", AtMobiles: []string{"13800000000"}, AtAll: true}
		if err := sender.SendTest(context.Background(), NotificationTypeDingTalk, cfg, "值班群"); err != nil {
			t.Fatalf("send: %v", err)
		}
		var payload struct {
			MsgType string `json:"msgtype"`
			At      struct {
				AtMobiles []string `json:"atMobiles"`
				IsAtAll   bool     `json:"isAtAll"`
			} `json:"at"`
		}
		if err := json.Unmarshal([]byte((*captured)[0].Body), &payload); err != nil {
			t.Fatal(err)
		}
		if payload.MsgType != "markdown" || !payload.At.IsAtAll || len(payload.At.AtMobiles) != 1 {
			t.Fatalf("unexpected dingtalk payload: %s", (*captured)[0].Body)
		}
	})
	t.Run("feishu card", func(t *testing.T) {
		sender, captured, base := newNotifyTestSender(t, notifyJSONResponse(`{"code":0,"msg":"success"}`))
		if err := sender.SendTest(context.Background(), NotificationTypeFeishu, NotificationChannelConfig{URL: base + "/open-apis/bot/v2/hook/x", AtAll: true}, "飞书群"); err != nil {
			t.Fatalf("send: %v", err)
		}
		body := (*captured)[0].Body
		for _, want := range []string{`"msg_type":"interactive"`, `"template":"blue"`, `\u003cat id=all\u003e\u003c/at\u003e`, "DWZ 通知测试：飞书群"} {
			if !strings.Contains(body, want) {
				t.Fatalf("feishu payload missing %q: %s", want, body)
			}
		}
	})
}

func TestNotificationSenderProviderErrors(t *testing.T) {
	cases := []struct {
		name    string
		typ     string
		cfg     NotificationChannelConfig
		body    string
		wantSub string
	}{
		{"wecom errcode", NotificationTypeWeCom, NotificationChannelConfig{URL: "https://x"}, `{"errcode":93000,"errmsg":"invalid webhook url"}`, "invalid webhook url"},
		{"wecom non-json", NotificationTypeWeCom, NotificationChannelConfig{URL: "https://x"}, `<html>oops</html>`, "non-JSON"},
		{"dingtalk errcode", NotificationTypeDingTalk, NotificationChannelConfig{URL: "https://x"}, `{"errcode":310000,"errmsg":"keywords not in content"}`, "keywords not in content"},
		{"feishu error", NotificationTypeFeishu, NotificationChannelConfig{URL: "https://x"}, `{"code":19024,"msg":"Key Words Not Found"}`, "Key Words Not Found"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sender, _, base := newNotifyTestSender(t, notifyJSONResponse(tc.body))
			cfg := tc.cfg
			cfg.URL = base + "/x"
			err := sender.SendTest(context.Background(), tc.typ, cfg, "测试")
			if err == nil || !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("error = %v, want substring %q", err, tc.wantSub)
			}
		})
	}
}

func TestNotificationSenderTelegramAndWxPusher(t *testing.T) {
	t.Run("telegram", func(t *testing.T) {
		sender, captured, _ := newNotifyTestSender(t, notifyJSONResponse(`{"ok":true,"result":{}}`))
		cfg := NotificationChannelConfig{BotToken: "123456:SECRET-TOKEN", ChatID: "-100123", TopicID: 42}
		if err := sender.SendTest(context.Background(), NotificationTypeTelegram, cfg, "TG <群>"); err != nil {
			t.Fatalf("send: %v", err)
		}
		req := (*captured)[0]
		if req.Path != "/bot123456:SECRET-TOKEN/sendMessage" {
			t.Fatalf("unexpected path: %s", req.Path)
		}
		var payload map[string]interface{}
		if err := json.Unmarshal([]byte(req.Body), &payload); err != nil {
			t.Fatal(err)
		}
		if payload["chat_id"] != "-100123" || payload["parse_mode"] != "HTML" || payload["message_thread_id"] != float64(42) {
			t.Fatalf("unexpected telegram payload: %s", req.Body)
		}
		text, _ := payload["text"].(string)
		if !strings.Contains(text, "TG &lt;群&gt;") || !strings.Contains(text, "<b>") {
			t.Fatalf("telegram text not escaped/html: %s", req.Body)
		}
		// No topic: message_thread_id omitted.
		cfg.TopicID = 0
		if err := sender.SendTest(context.Background(), NotificationTypeTelegram, cfg, "TG"); err != nil {
			t.Fatalf("send without topic: %v", err)
		}
		if strings.Contains((*captured)[1].Body, "message_thread_id") {
			t.Fatalf("topic id must be omitted when zero: %s", (*captured)[1].Body)
		}
	})
	t.Run("telegram failure", func(t *testing.T) {
		sender, _, _ := newNotifyTestSender(t, notifyJSONResponse(`{"ok":false,"description":"Bad Request: chat not found"}`))
		err := sender.SendTest(context.Background(), NotificationTypeTelegram, NotificationChannelConfig{BotToken: "123456:SECRET-TOKEN", ChatID: "1"}, "TG")
		if err == nil || !strings.Contains(err.Error(), "chat not found") {
			t.Fatalf("error = %v", err)
		}
		if strings.Contains(err.Error(), "SECRET-TOKEN") {
			t.Fatalf("error leaked bot token: %v", err)
		}
	})
	t.Run("wxpusher", func(t *testing.T) {
		sender, captured, _ := newNotifyTestSender(t, notifyJSONResponse(`{"code":1000,"msg":"处理成功","success":true}`))
		cfg := NotificationChannelConfig{AppToken: "AT_apptoken", UIDs: []string{"UID_a"}, TopicIDs: []string{"TOPIC_b"}}
		if err := sender.SendTest(context.Background(), NotificationTypeWxPusher, cfg, "WxPusher"); err != nil {
			t.Fatalf("send: %v", err)
		}
		req := (*captured)[0]
		if req.Path != "/api/send/message" {
			t.Fatalf("unexpected path: %s", req.Path)
		}
		var payload map[string]interface{}
		if err := json.Unmarshal([]byte(req.Body), &payload); err != nil {
			t.Fatal(err)
		}
		if payload["appToken"] != "AT_apptoken" || payload["contentType"] != float64(3) || payload["uids"].([]interface{})[0] != "UID_a" || payload["topicIds"].([]interface{})[0] != "TOPIC_b" {
			t.Fatalf("unexpected wxpusher payload: %s", req.Body)
		}
	})
	t.Run("wxpusher code 1000 without success flag", func(t *testing.T) {
		sender, _, _ := newNotifyTestSender(t, notifyJSONResponse(`{"code":1000,"msg":"ok"}`))
		if err := sender.SendTest(context.Background(), NotificationTypeWxPusher, NotificationChannelConfig{AppToken: "AT_apptoken", UIDs: []string{"UID_a"}}, "Wx"); err != nil {
			t.Fatalf("send: %v", err)
		}
	})
}

func TestNotificationSenderCustomWebhook(t *testing.T) {
	t.Run("post with template and headers", func(t *testing.T) {
		sender, captured, base := newNotifyTestSender(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		})
		cfg := NotificationChannelConfig{
			URL:          base + "/notify",
			Method:       "POST",
			Headers:      map[string]string{"Authorization": "Bearer secret", "X-Custom": "one"},
			ContentType:  "application/vnd.dwz+json",
			BodyTemplate: `{"msg":"{title}","body":"{content}","status":"{status}"}`,
		}
		if err := sender.SendTest(context.Background(), NotificationTypeWebhook, cfg, `运维"群`); err != nil {
			t.Fatalf("send: %v", err)
		}
		req := (*captured)[0]
		if req.Header.Get("Authorization") != "Bearer secret" || req.Header.Get("X-Custom") != "one" || req.Header.Get("Content-Type") != "application/vnd.dwz+json" {
			t.Fatalf("unexpected headers: %+v", req.Header)
		}
		if !strings.Contains(req.Body, `\"群`) || !strings.Contains(req.Body, `"status":"test"`) {
			t.Fatalf("template values not JSON-escaped: %s", req.Body)
		}
		var payload map[string]string
		if err := json.Unmarshal([]byte(req.Body), &payload); err != nil {
			t.Fatalf("template produced invalid JSON: %v (%s)", err, req.Body)
		}
	})
	t.Run("get with query", func(t *testing.T) {
		sender, captured, base := newNotifyTestSender(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		})
		cfg := NotificationChannelConfig{URL: base + "/notify?token=abc", Method: "GET"}
		if err := sender.SendTest(context.Background(), NotificationTypeWebhook, cfg, "GET 渠道"); err != nil {
			t.Fatalf("send: %v", err)
		}
		req := (*captured)[0]
		if req.Method != http.MethodGet || !strings.Contains(req.Query, "token=abc") || !strings.Contains(req.Query, "status=test") {
			t.Fatalf("unexpected GET request: %+v", req)
		}
		if req.Body != "" {
			t.Fatalf("GET must not have a body: %q", req.Body)
		}
	})
	t.Run("default payload and failure", func(t *testing.T) {
		sender, captured, base := newNotifyTestSender(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, "upstream exploded")
		})
		cfg := NotificationChannelConfig{URL: base + "/notify", Headers: map[string]string{"X-Test": "1"}}
		err := sender.SendTest(context.Background(), NotificationTypeWebhook, cfg, "Hook")
		if err == nil || !strings.Contains(err.Error(), "HTTP 500") || !strings.Contains(err.Error(), "upstream exploded") {
			t.Fatalf("error = %v", err)
		}
		var payload map[string]interface{}
		if err := json.Unmarshal([]byte((*captured)[0].Body), &payload); err != nil {
			t.Fatal(err)
		}
		if payload["test"] != true || payload["status"] != "test" || payload["title"] != "DWZ 通知测试：Hook" {
			t.Fatalf("unexpected default payload: %s", (*captured)[0].Body)
		}
	})
}

func TestNotificationSenderDoesNotLeakURLSecretsOnTransportError(t *testing.T) {
	// The safe client refuses loopback dials; even then the wrapped error must not
	// echo the Telegram URL containing the bot token.
	sender := &httpNotificationSender{
		client:       pkg.NewSafeHTTPClient(time.Second),
		telegramBase: "http://127.0.0.1:1",
		now:          time.Now,
	}
	err := sender.SendTest(context.Background(), NotificationTypeTelegram, NotificationChannelConfig{BotToken: "123456:SUPERSECRETTOKEN", ChatID: "1"}, "x")
	if err == nil {
		t.Fatal("expected transport error")
	}
	if strings.Contains(err.Error(), "SUPERSECRETTOKEN") || strings.Contains(err.Error(), "/bot123456") {
		t.Fatalf("transport error leaked URL secret: %v", err)
	}
}
