package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
)

type fakeNotificationChannelSvc struct {
	channels     []service.NotificationChannelDTO
	listErr      error
	createInput  service.NotificationChannelInput
	createErr    error
	updateID     uint64
	updateInput  service.NotificationChannelInput
	updateErr    error
	deleteID     uint64
	deleteErr    error
	testID       uint64
	testErr      error
	gateway      []service.NotificationChannelDispatch
	gatewayErr   error
	gatewayCalls int
}

func (f *fakeNotificationChannelSvc) List() ([]service.NotificationChannelDTO, error) {
	return f.channels, f.listErr
}

func (f *fakeNotificationChannelSvc) Create(input service.NotificationChannelInput) (*service.NotificationChannelDTO, error) {
	f.createInput = input
	if f.createErr != nil {
		return nil, f.createErr
	}
	cfg := input.Config
	if cfg.URL != "" {
		cfg.URL = service.NotificationSecretMask
	}
	return &service.NotificationChannelDTO{ID: 5, Name: input.Name, Type: input.Type, Config: cfg}, nil
}

func (f *fakeNotificationChannelSvc) Update(id uint64, input service.NotificationChannelInput) (*service.NotificationChannelDTO, error) {
	f.updateID = id
	f.updateInput = input
	if f.updateErr != nil {
		return nil, f.updateErr
	}
	return &service.NotificationChannelDTO{ID: id, Name: input.Name, Type: input.Type}, nil
}

func (f *fakeNotificationChannelSvc) Delete(id uint64) error {
	f.deleteID = id
	return f.deleteErr
}

func (f *fakeNotificationChannelSvc) Test(_ context.Context, id uint64) error {
	f.testID = id
	return f.testErr
}

func (f *fakeNotificationChannelSvc) EnabledChannels() ([]service.NotificationChannelDispatch, error) {
	f.gatewayCalls++
	return f.gateway, f.gatewayErr
}

func notifyHandlerContext(method, target, body string, params gin.Params) (*gin.Context, *httptest.ResponseRecorder) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	c.Request = req
	c.Params = params
	c.Set("user_id", uint64(7))
	return c, w
}

func decodeNotifyEnvelope(t *testing.T, w *httptest.ResponseRecorder) (int, map[string]interface{}) {
	t.Helper()
	var env struct {
		Code int                    `json:"code"`
		Msg  string                 `json:"msg"`
		Data map[string]interface{} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("invalid JSON response: %v; body=%s", err, w.Body.String())
	}
	return env.Code, env.Data
}

func TestNotificationChannelHandlerCreateUpdateDeleteAndTest(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := &fakeNotificationChannelSvc{}
	h := NewNotificationChannelHandler(svc, nil)

	// create: request fields are passed through; the API response must stay masked.
	body := `{"name":"运维群","type":"wecom","enabled":false,"config":{"url":"https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=SECRET"}}`
	c, w := notifyHandlerContext(http.MethodPost, "/admin/api/notification-channels", body, nil)
	h.Create(c)
	if w.Code != http.StatusOK {
		t.Fatalf("create status = %d, body=%s", w.Code, w.Body.String())
	}
	if svc.createInput.Name != "运维群" || svc.createInput.Type != "wecom" || svc.createInput.Enabled == nil || *svc.createInput.Enabled {
		t.Fatalf("create input = %+v", svc.createInput)
	}
	if !strings.Contains(svc.createInput.Config.URL, "SECRET") {
		t.Fatalf("request URL not passed through: %+v", svc.createInput.Config)
	}
	if strings.Contains(w.Body.String(), "SECRET") || !strings.Contains(w.Body.String(), service.NotificationSecretMask) {
		t.Fatalf("create response leaked secret or omitted mask: %s", w.Body.String())
	}

	// update
	c, w = notifyHandlerContext(http.MethodPut, "/admin/api/notification-channels/5", `{"name":"新名","type":"wecom","config":{"url":"******"}}`, gin.Params{{Key: "id", Value: "5"}})
	h.Update(c)
	if w.Code != http.StatusOK || svc.updateID != 5 || svc.updateInput.Name != "新名" {
		t.Fatalf("update status=%d id=%d input=%+v body=%s", w.Code, svc.updateID, svc.updateInput, w.Body.String())
	}

	// delete
	c, w = notifyHandlerContext(http.MethodDelete, "/admin/api/notification-channels/5", "", gin.Params{{Key: "id", Value: "5"}})
	h.Delete(c)
	if w.Code != http.StatusOK || svc.deleteID != 5 {
		t.Fatalf("delete status=%d id=%d body=%s", w.Code, svc.deleteID, w.Body.String())
	}

	// test send
	c, w = notifyHandlerContext(http.MethodPost, "/admin/api/notification-channels/5/test", "", gin.Params{{Key: "id", Value: "5"}})
	h.Test(c)
	if w.Code != http.StatusOK || svc.testID != 5 {
		t.Fatalf("test status=%d id=%d body=%s", w.Code, svc.testID, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"sent":true`) {
		t.Fatalf("test response = %s", w.Body.String())
	}
}

func TestNotificationChannelHandlerErrorMapping(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cases := []struct {
		name       string
		err        error
		createWant int
		testWant   int
		createSub  string
		testSub    string
	}{
		{"validation", &service.NotificationValidationError{Message: "请填写渠道名称"}, http.StatusBadRequest, http.StatusBadRequest, "请填写渠道名称", "请填写渠道名称"},
		{"not found", service.ErrNotificationChannelNotFound, http.StatusNotFound, http.StatusNotFound, "通知渠道不存在", "通知渠道不存在"},
		{"type immutable", service.ErrNotificationChannelTypeImmutable, http.StatusBadRequest, http.StatusBadRequest, "不可修改", "不可修改"},
		{"decrypt", service.ErrNotificationChannelConfigDecrypt, http.StatusInternalServerError, http.StatusInternalServerError, "无法解密", "无法解密"},
		{"create db error", errors.New("db is down"), http.StatusInternalServerError, http.StatusBadGateway, "保存通知渠道失败", "测试发送失败"},
		{"sender", errors.New("HTTP 500: upstream exploded"), http.StatusInternalServerError, http.StatusBadGateway, "保存通知渠道失败", "HTTP 500: upstream exploded"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := NewNotificationChannelHandler(&fakeNotificationChannelSvc{createErr: tc.err, testErr: tc.err}, nil)
			c, w := notifyHandlerContext(http.MethodPost, "/admin/api/notification-channels", `{"name":"x","type":"wecom","config":{}}`, nil)
			h.Create(c)
			if w.Code != tc.createWant || !strings.Contains(w.Body.String(), tc.createSub) {
				t.Fatalf("create status=%d want %d body=%s", w.Code, tc.createWant, w.Body.String())
			}
			c, w = notifyHandlerContext(http.MethodPost, "/admin/api/notification-channels/5/test", "", gin.Params{{Key: "id", Value: "5"}})
			h.Test(c)
			if w.Code != tc.testWant || !strings.Contains(w.Body.String(), tc.testSub) {
				t.Fatalf("test status=%d want %d body=%s", w.Code, tc.testWant, w.Body.String())
			}
		})
	}
}

func TestNotificationChannelHandlerRejectsMalformedRequests(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := &fakeNotificationChannelSvc{}
	h := NewNotificationChannelHandler(svc, nil)
	bad := []struct {
		name   string
		call   func(*gin.Context)
		method string
		body   string
		params gin.Params
	}{
		{"create bad json", h.Create, http.MethodPost, "{bad", nil},
		{"update bad id", h.Update, http.MethodPut, `{"name":"x"}`, gin.Params{{Key: "id", Value: "abc"}}},
		{"update zero id", h.Update, http.MethodPut, `{"name":"x"}`, gin.Params{{Key: "id", Value: "0"}}},
		{"delete bad id", h.Delete, http.MethodDelete, "", gin.Params{{Key: "id", Value: "-1"}}},
		{"test bad id", h.Test, http.MethodPost, "", gin.Params{{Key: "id", Value: "x"}}},
	}
	for _, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			c, w := notifyHandlerContext(tc.method, "/admin/api/notification-channels", tc.body, tc.params)
			tc.call(c)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400; body=%s", w.Code, w.Body.String())
			}
		})
	}
}

func TestNotificationChannelHandlerListAndListError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewNotificationChannelHandler(&fakeNotificationChannelSvc{channels: []service.NotificationChannelDTO{
		{ID: 1, Name: "运维群", Type: service.NotificationTypeWeCom, Enabled: true,
			Config: service.NotificationChannelConfig{URL: service.NotificationSecretMask}},
	}}, nil)
	c, w := notifyHandlerContext(http.MethodGet, "/admin/api/notification-channels", "", nil)
	h.List(c)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "运维群") || !strings.Contains(w.Body.String(), service.NotificationSecretMask) {
		t.Fatalf("list status=%d body=%s", w.Code, w.Body.String())
	}
	h = NewNotificationChannelHandler(&fakeNotificationChannelSvc{listErr: errors.New("db down")}, nil)
	c, w = notifyHandlerContext(http.MethodGet, "/admin/api/notification-channels", "", nil)
	h.List(c)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("list error status = %d, want 500", w.Code)
	}
}

func TestNotificationChannelHandlerGatewayConfigAuth(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const token = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	svc := &fakeNotificationChannelSvc{gateway: []service.NotificationChannelDispatch{{
		ID: 3, Name: "值班群", Type: service.NotificationTypeWeCom,
		Config: service.NotificationChannelConfig{URL: "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=real"},
	}}}
	h := NewNotificationChannelHandler(svc, nil).WithGatewayToken(token)

	noTokenCases := []struct {
		name   string
		header string
	}{
		{"no header", ""},
		{"wrong token", "Bearer wrong"},
		{"missing bearer prefix", token},
		{"basic auth", "Basic " + token},
		{"empty bearer", "Bearer "},
	}
	for _, tc := range noTokenCases {
		t.Run(tc.name, func(t *testing.T) {
			c, w := notifyHandlerContext(http.MethodGet, "/admin/api/notification-channels/gateway-config", "", nil)
			if tc.header != "" {
				c.Request.Header.Set("Authorization", tc.header)
			}
			h.GatewayConfig(c)
			if w.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401; body=%s", w.Code, w.Body.String())
			}
			if svc.gatewayCalls != 0 {
				t.Fatalf("rejected gateway request must not read channels (calls=%d)", svc.gatewayCalls)
			}
		})
	}

	c, w := notifyHandlerContext(http.MethodGet, "/admin/api/notification-channels/gateway-config", "", nil)
	c.Request.Header.Set("Authorization", "Bearer "+token)
	h.GatewayConfig(c)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", w.Code, w.Body.String())
	}
	if svc.gatewayCalls != 1 || !strings.Contains(w.Body.String(), `"channels"`) || !strings.Contains(w.Body.String(), "real") {
		t.Fatalf("gateway payload = %s", w.Body.String())
	}

	// An unconfigured server token must fail closed even when the client sends
	// something that looks valid.
	h = NewNotificationChannelHandler(svc, nil)
	c, w = notifyHandlerContext(http.MethodGet, "/admin/api/notification-channels/gateway-config", "", nil)
	c.Request.Header.Set("Authorization", "Bearer "+token)
	h.GatewayConfig(c)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("unconfigured token status = %d, want 401", w.Code)
	}

	h = NewNotificationChannelHandler(&fakeNotificationChannelSvc{gatewayErr: errors.New("decrypt failed")}, nil).WithGatewayToken(token)
	c, w = notifyHandlerContext(http.MethodGet, "/admin/api/notification-channels/gateway-config", "", nil)
	c.Request.Header.Set("Authorization", "Bearer "+token)
	h.GatewayConfig(c)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("gateway service error status = %d, want 500", w.Code)
	}
}

func TestNotificationChannelHandlerGatewayToken(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const token = "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"
	h := NewNotificationChannelHandler(&fakeNotificationChannelSvc{}, nil).WithGatewayToken(token)
	c, w := notifyHandlerContext(http.MethodGet, "/admin/api/notification-channels/gateway-token", "", nil)
	h.GatewayToken(c)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", w.Code, w.Body.String())
	}
	code, data := decodeNotifyEnvelope(t, w)
	if code != 0 || data["token"] != token {
		t.Fatalf("gateway token payload = %s", w.Body.String())
	}
	h = NewNotificationChannelHandler(&fakeNotificationChannelSvc{}, nil)
	c, w = notifyHandlerContext(http.MethodGet, "/admin/api/notification-channels/gateway-token", "", nil)
	h.GatewayToken(c)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("unconfigured token status = %d, want 503", w.Code)
	}
}
