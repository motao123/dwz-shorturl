package handler

import (
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"testing"

	"dwz-admin/internal/model"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
)

// smsGuardRows builds the effective existing config rows for the SMS/register
// save guard tests. Values are sorted so the fixture is deterministic.
func smsGuardRows(values map[string]string) []model.SystemConfig {
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]model.SystemConfig, 0, len(keys))
	for _, k := range keys {
		out = append(out, model.SystemConfig{ConfigKey: k, ConfigValue: values[k], ValueType: "string"})
	}
	return out
}

// smsGuardDisabledBase is a complete but disabled SMS configuration with email
// registration: saving unrelated keys or enabling SMS with a complete form
// should be accepted.
func smsGuardDisabledBase() map[string]string {
	return map[string]string{
		service.KeySMSEnabled:          "false",
		service.KeySMSAPIURL:           "https://ffsms.0654.cn/api/v1/send",
		service.KeySMSAccount:          "acct",
		service.KeySMSPassword:         "real-secret",
		service.KeySMSSign:             "短网址",
		service.KeySMSTemplate:         "您的验证码为 {code}，{minutes} 分钟内有效。",
		service.KeySMSCodeTTL:          "300",
		service.KeySMSSendInterval:     "60",
		service.KeySMSDailyLimit:       "10",
		service.KeySMSGlobalDailyLimit: "500",
		service.KeyRegistrationMode:    "email",
	}
}

func smsGuardPayload(pairs ...string) string {
	items := make([]map[string]string, 0, len(pairs)/2)
	for i := 0; i+1 < len(pairs); i += 2 {
		items = append(items, map[string]string{"config_key": pairs[i], "config_value": pairs[i+1]})
	}
	raw, _ := json.Marshal(map[string]interface{}{"configs": items})
	return string(raw)
}

func smsGuardValues(batch []model.SystemConfig) map[string]string {
	out := make(map[string]string, len(batch))
	for _, cfg := range batch {
		out[cfg.ConfigKey] = cfg.ConfigValue
	}
	return out
}

func TestConfigBatchUpdateRejectsInvalidRegistrationMode(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := &fakeConfigService{configs: smsGuardRows(smsGuardDisabledBase())}
	h := NewConfigHandler(svc, nil)

	c, w := configTestContext(http.MethodPut, "/admin/api/configs",
		smsGuardPayload(service.KeyRegistrationMode, "sms"), nil)
	h.BatchUpdate(c)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body=%s", w.Code, w.Body.String())
	}
	if body := w.Body.String(); !strings.Contains(body, "注册方式") {
		t.Fatalf("response should explain the invalid registration mode in Chinese: %s", body)
	}
	if svc.lastBatch != nil {
		t.Fatalf("invalid registration mode must not be persisted, got %+v", svc.lastBatch)
	}
}

func TestConfigBatchUpdateRejectsIncompleteSMSEnable(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cases := []struct {
		name     string
		existing func(map[string]string)
		payload  []string
		wantSub  string
	}{
		{
			name:     "public plain HTTP API URL",
			existing: func(map[string]string) {},
			payload: []string{
				service.KeySMSEnabled, "true",
				service.KeySMSAPIURL, "http://120.26.69.132:7891/api/v1/send",
			},
			wantSub: "HTTPS",
		},
		{
			name:     "non-loopback HTTP hostname",
			existing: func(map[string]string) {},
			payload: []string{
				service.KeySMSEnabled, "true",
				service.KeySMSAPIURL, "http://sms.example.com/api/v1/send",
			},
			wantSub: "HTTPS",
		},
		{
			name:     "missing sign",
			existing: func(m map[string]string) { m[service.KeySMSSign] = "" },
			payload:  []string{service.KeySMSEnabled, "true"},
			wantSub:  "签名",
		},
		{
			name:     "missing account",
			existing: func(m map[string]string) { m[service.KeySMSAccount] = "" },
			payload:  []string{service.KeySMSEnabled, "true"},
			wantSub:  "账号",
		},
		{
			name:     "missing password via mask round-trip",
			existing: func(m map[string]string) { m[service.KeySMSPassword] = "" },
			payload: []string{
				service.KeySMSEnabled, "true",
				service.KeySMSPassword, configValueMask,
			},
			wantSub: "密码",
		},
		{
			name:     "template without {code}",
			existing: func(m map[string]string) { m[service.KeySMSTemplate] = "您的验证码已发送" },
			payload:  []string{service.KeySMSEnabled, "true"},
			wantSub:  "{code}",
		},
		{
			name:     "out-of-range code TTL",
			existing: func(map[string]string) {},
			payload: []string{
				service.KeySMSEnabled, "true",
				service.KeySMSCodeTTL, "999999",
			},
			wantSub: "验证码有效期",
		},
		{
			name:     "out-of-range global budget",
			existing: func(map[string]string) {},
			payload: []string{
				service.KeySMSEnabled, "true",
				service.KeySMSGlobalDailyLimit, "-1",
			},
			wantSub: "全站每日发送上限",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			existing := smsGuardDisabledBase()
			tc.existing(existing)
			svc := &fakeConfigService{configs: smsGuardRows(existing)}
			h := NewConfigHandler(svc, nil)
			c, w := configTestContext(http.MethodPut, "/admin/api/configs", smsGuardPayload(tc.payload...), nil)
			h.BatchUpdate(c)

			if w.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400; body=%s", w.Code, w.Body.String())
			}
			body := w.Body.String()
			if !strings.Contains(body, tc.wantSub) {
				t.Fatalf("error body should contain %q in Chinese: %s", tc.wantSub, body)
			}
			if svc.lastBatch != nil {
				t.Fatalf("invalid SMS configuration must not be persisted, got %+v", svc.lastBatch)
			}
		})
	}
}

func TestConfigBatchUpdateRejectsPhoneModeWithoutCompleteSMS(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("SMS disabled", func(t *testing.T) {
		svc := &fakeConfigService{configs: smsGuardRows(smsGuardDisabledBase())}
		h := NewConfigHandler(svc, nil)
		c, w := configTestContext(http.MethodPut, "/admin/api/configs",
			smsGuardPayload(service.KeyRegistrationMode, "phone"), nil)
		h.BatchUpdate(c)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400; body=%s", w.Code, w.Body.String())
		}
		body := w.Body.String()
		if !strings.Contains(body, "强制手机号注册") || !strings.Contains(body, "短信") {
			t.Fatalf("error should explain the phone-mode/SMS requirement: %s", body)
		}
		if svc.lastBatch != nil {
			t.Fatalf("phone mode without SMS must not be persisted, got %+v", svc.lastBatch)
		}
	})

	t.Run("SMS enabled but incomplete", func(t *testing.T) {
		existing := smsGuardDisabledBase()
		existing[service.KeySMSEnabled] = "true"
		existing[service.KeySMSSign] = ""
		svc := &fakeConfigService{configs: smsGuardRows(existing)}
		h := NewConfigHandler(svc, nil)
		c, w := configTestContext(http.MethodPut, "/admin/api/configs",
			smsGuardPayload(service.KeyRegistrationMode, "phone"), nil)
		h.BatchUpdate(c)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400; body=%s", w.Code, w.Body.String())
		}
		body := w.Body.String()
		if !strings.Contains(body, "强制手机号注册") || !strings.Contains(body, "签名") {
			t.Fatalf("error should mention phone mode and the missing sign: %s", body)
		}
		if svc.lastBatch != nil {
			t.Fatalf("incomplete phone-mode save must not be persisted, got %+v", svc.lastBatch)
		}
	})
}

func TestConfigBatchUpdateAllowsPhoneModeWithCompleteSMSAndKeepsMaskedPassword(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := &fakeConfigService{configs: smsGuardRows(smsGuardDisabledBase())}
	h := NewConfigHandler(svc, nil)

	payload := smsGuardPayload(
		service.KeyRegistrationMode, "phone",
		service.KeySMSEnabled, "true",
		service.KeySMSPassword, configValueMask,
		service.KeySMSGlobalDailyLimit, "800",
	)
	c, w := configTestContext(http.MethodPut, "/admin/api/configs", payload, nil)
	h.BatchUpdate(c)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	got := smsGuardValues(svc.lastBatch)
	if got[service.KeySMSEnabled] != "true" || got[service.KeyRegistrationMode] != "phone" {
		t.Fatalf("merged values not persisted: %+v", got)
	}
	if got[service.KeySMSPassword] != "real-secret" {
		t.Fatalf("masked password round-trip overwrote stored secret: %q", got[service.KeySMSPassword])
	}
	if got[service.KeySMSGlobalDailyLimit] != "800" {
		t.Fatalf("global budget not persisted: %q", got[service.KeySMSGlobalDailyLimit])
	}
}

func TestConfigBatchUpdateAllowsUnrelatedSaveWhileSMSDisabled(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := &fakeConfigService{configs: smsGuardRows(smsGuardDisabledBase())}
	h := NewConfigHandler(svc, nil)

	c, w := configTestContext(http.MethodPut, "/admin/api/configs",
		smsGuardPayload("site.name", "新站名"), nil)
	h.BatchUpdate(c)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	if len(svc.lastBatch) != 1 || svc.lastBatch[0].ConfigKey != "site.name" {
		t.Fatalf("unrelated save should persist only its own key, got %+v", svc.lastBatch)
	}
}

type fakeConfigServiceWithHistory struct {
	*fakeConfigService
	entry *model.SystemConfigHistory
}

func (f *fakeConfigServiceWithHistory) HistoryByID(uint64) (*model.SystemConfigHistory, error) {
	return f.entry, nil
}

// Rollback is a second write path into system_configs: it must apply the same
// SMS/registration guard as BatchUpdate so an operator cannot restore a
// phone-only mode with SMS disabled or an old public HTTP endpoint.
func TestConfigRollbackAppliesSMSGuard(t *testing.T) {
	gin.SetMode(gin.TestMode)
	params := gin.Params{{Key: "id", Value: "7"}}

	t.Run("restore phone mode while SMS disabled", func(t *testing.T) {
		base := &fakeConfigService{configs: smsGuardRows(smsGuardDisabledBase())}
		svc := &fakeConfigServiceWithHistory{
			fakeConfigService: base,
			entry:             &model.SystemConfigHistory{ID: 7, ConfigKey: service.KeyRegistrationMode, OldValue: "phone"},
		}
		h := NewConfigHandler(svc, nil)
		c, w := configTestContext(http.MethodPost, "/admin/api/configs/history/7/rollback", "", params)
		h.RollbackHistory(c)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400; body=%s", w.Code, w.Body.String())
		}
		if body := w.Body.String(); !strings.Contains(body, "强制手机号注册") {
			t.Fatalf("rollback error should explain the phone-mode/SMS requirement: %s", body)
		}
		if base.lastUpdatedBy != 0 {
			t.Fatalf("rollback must not be persisted when validation fails, updatedBy=%d", base.lastUpdatedBy)
		}
	})

	t.Run("restore public plain HTTP API URL", func(t *testing.T) {
		existing := smsGuardDisabledBase()
		existing[service.KeySMSEnabled] = "true"
		base := &fakeConfigService{configs: smsGuardRows(existing)}
		svc := &fakeConfigServiceWithHistory{
			fakeConfigService: base,
			entry: &model.SystemConfigHistory{
				ID: 7, ConfigKey: service.KeySMSAPIURL,
				OldValue: "http://120.26.69.132:7891/api/v1/send",
			},
		}
		h := NewConfigHandler(svc, nil)
		c, w := configTestContext(http.MethodPost, "/admin/api/configs/history/7/rollback", "", params)
		h.RollbackHistory(c)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400; body=%s", w.Code, w.Body.String())
		}
		if body := w.Body.String(); !strings.Contains(body, "HTTPS") {
			t.Fatalf("rollback error should mention HTTPS: %s", body)
		}
		if base.lastUpdatedBy != 0 {
			t.Fatalf("rollback must not be persisted when validation fails, updatedBy=%d", base.lastUpdatedBy)
		}
	})

	t.Run("consistent rollback succeeds", func(t *testing.T) {
		existing := smsGuardDisabledBase()
		existing[service.KeySMSEnabled] = "true"
		base := &fakeConfigService{
			configs:     smsGuardRows(existing),
			rollbackCfg: &model.SystemConfig{ConfigKey: service.KeyRegistrationMode},
		}
		svc := &fakeConfigServiceWithHistory{
			fakeConfigService: base,
			entry:             &model.SystemConfigHistory{ID: 7, ConfigKey: service.KeyRegistrationMode, OldValue: "phone"},
		}
		h := NewConfigHandler(svc, nil)
		c, w := configTestContext(http.MethodPost, "/admin/api/configs/history/7/rollback", "", params)
		h.RollbackHistory(c)
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body=%s", w.Code, w.Body.String())
		}
		if base.lastUpdatedBy != 7 {
			t.Fatalf("rollback should be persisted, updatedBy=%d", base.lastUpdatedBy)
		}
	})
}

// A future/legacy inconsistent row (phone mode while SMS is incomplete) must
// not make every unrelated config save impossible: the error must tell the
// operator exactly what to fix, and nothing is persisted.
func TestConfigBatchUpdateRejectsInconsistentExistingPhoneMode(t *testing.T) {
	gin.SetMode(gin.TestMode)
	existing := smsGuardDisabledBase()
	existing[service.KeyRegistrationMode] = "phone"
	svc := &fakeConfigService{configs: smsGuardRows(existing)}
	h := NewConfigHandler(svc, nil)

	c, w := configTestContext(http.MethodPut, "/admin/api/configs",
		smsGuardPayload("site.name", "新站名"), nil)
	h.BatchUpdate(c)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body=%s", w.Code, w.Body.String())
	}
	if body := w.Body.String(); !strings.Contains(body, "强制手机号注册") {
		t.Fatalf("error should explain the inconsistent phone-mode state: %s", body)
	}
	if svc.lastBatch != nil {
		t.Fatalf("inconsistent snapshot must not be persisted, got %+v", svc.lastBatch)
	}
}
