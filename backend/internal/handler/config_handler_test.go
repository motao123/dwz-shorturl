package handler

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"dwz-admin/internal/model"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
)

type fakeConfigService struct {
	configs       []model.SystemConfig
	history       []model.SystemConfigHistory
	batchErr      error
	rollbackErr   error
	rollbackCfg   *model.SystemConfig
	lastBatch     []model.SystemConfig
	lastLimit     int
	lastUpdatedBy uint64
}

func (f *fakeConfigService) GetAll() ([]model.SystemConfig, error) {
	out := make([]model.SystemConfig, len(f.configs))
	copy(out, f.configs)
	return out, nil
}

func (f *fakeConfigService) BatchUpdate(configs []model.SystemConfig, updatedBy uint64) error {
	f.lastBatch = append([]model.SystemConfig(nil), configs...)
	f.lastUpdatedBy = updatedBy
	return f.batchErr
}

func (f *fakeConfigService) ListHistory(limit int) ([]model.SystemConfigHistory, error) {
	f.lastLimit = limit
	return append([]model.SystemConfigHistory(nil), f.history...), nil
}

func (f *fakeConfigService) Rollback(historyID, updatedBy uint64) (*model.SystemConfig, error) {
	f.lastUpdatedBy = updatedBy
	if f.rollbackErr != nil {
		return nil, f.rollbackErr
	}
	return f.rollbackCfg, nil
}

func (f *fakeConfigService) WithRuntimeConfig(*service.RuntimeConfig) service.ConfigService {
	return f
}

func configTestContext(method, target, body string, params gin.Params) (*gin.Context, *httptest.ResponseRecorder) {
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

func TestConfigHandlerGetAllMasksSecrets(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := &fakeConfigService{configs: []model.SystemConfig{
		{ConfigKey: "site.name", ConfigValue: "DWZ"},
		{ConfigKey: "smtp.password", ConfigValue: "real-secret"},
		{ConfigKey: "custom.api_token", ConfigValue: "tok-123"},
		{ConfigKey: "smtp.password.empty", ConfigValue: ""},
	}}
	h := NewConfigHandler(svc, nil)
	c, w := configTestContext(http.MethodGet, "/admin/api/configs", "", nil)
	h.GetAll(c)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	for _, want := range []string{`"site.name"`, `"DWZ"`, `"******"`} {
		if !strings.Contains(body, want) {
			t.Errorf("response missing %q: %s", want, body)
		}
	}
	if strings.Contains(body, "real-secret") || strings.Contains(body, "tok-123") {
		t.Fatalf("secret value leaked in GetAll response: %s", body)
	}
}

func TestConfigHandlerBatchUpdateMergesMissingFieldsAndKeepsMaskedSecret(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := &fakeConfigService{configs: []model.SystemConfig{
		{ConfigKey: "site.name", ConfigValue: "Old Site", ValueType: "string", Description: "站点名"},
		{ConfigKey: "smtp.password", ConfigValue: "real-secret", ValueType: "string", Description: "SMTP 口令"},
		{ConfigKey: "smtp.port", ConfigValue: "25", ValueType: "int", Description: "端口"},
	}}
	h := NewConfigHandler(svc, nil)
	payload := `{"configs":[
		{"config_key":"site.name","config_value":"New Site"},
		{"config_key":"smtp.password","config_value":"******"},
		{"config_key":"smtp.port","config_value":"465"},
		{"config_key":"feature.new","config_value":"1"}
	]}`
	c, w := configTestContext(http.MethodPut, "/admin/api/configs", payload, nil)
	h.BatchUpdate(c)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", w.Code, w.Body.String())
	}
	if len(svc.lastBatch) != 4 {
		t.Fatalf("BatchUpdate got %d items, want 4", len(svc.lastBatch))
	}
	byKey := map[string]model.SystemConfig{}
	for _, cfg := range svc.lastBatch {
		byKey[cfg.ConfigKey] = cfg
	}
	if got := byKey["smtp.password"].ConfigValue; got != "real-secret" {
		t.Errorf("masked secret round-trip overwrote stored value with %q", got)
	}
	if got := byKey["smtp.password"].Description; got != "SMTP 口令" {
		t.Errorf("description should be preserved on partial update, got %q", got)
	}
	if got := byKey["smtp.port"]; got.ValueType != "int" || got.ConfigValue != "465" || got.Description != "端口" {
		t.Errorf("partial update lost metadata: %+v", got)
	}
	if got := byKey["feature.new"].ValueType; got != "string" {
		t.Errorf("new key should default to string, got %q", got)
	}
	if svc.lastUpdatedBy != 7 {
		t.Errorf("updatedBy = %d, want 7", svc.lastUpdatedBy)
	}
}

func TestConfigHandlerBatchUpdateRejectsEmptyPayload(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewConfigHandler(&fakeConfigService{}, nil)
	c, w := configTestContext(http.MethodPut, "/admin/api/configs", `{"configs":[]}`, nil)
	h.BatchUpdate(c)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Code)
	}
}

func TestConfigHandlerListHistoryMasksSensitiveValues(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := &fakeConfigService{history: []model.SystemConfigHistory{
		{ID: 1, ConfigKey: "site.name", OldValue: "A", NewValue: "B"},
		{ID: 2, ConfigKey: "smtp.password", OldValue: "old-secret", NewValue: "new-secret"},
	}}
	h := NewConfigHandler(svc, nil)
	c, w := configTestContext(http.MethodGet, "/admin/api/configs/history?limit=3", "", nil)
	h.ListHistory(c)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	if strings.Contains(body, "old-secret") || strings.Contains(body, "new-secret") {
		t.Fatalf("history leaked sensitive values: %s", body)
	}
	if !strings.Contains(body, `"site.name"`) || !strings.Contains(body, `"A"`) || !strings.Contains(body, `"B"`) {
		t.Errorf("non-sensitive history entries missing: %s", body)
	}
	if svc.lastLimit != 3 {
		t.Errorf("limit = %d, want 3", svc.lastLimit)
	}
}

func TestConfigHandlerRollbackStatusMapping(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewConfigHandler(&fakeConfigService{rollbackCfg: &model.SystemConfig{ConfigKey: "site.name"}}, nil)

	c, w := configTestContext(http.MethodPost, "/admin/api/configs/history/abc/rollback", "", gin.Params{{Key: "id", Value: "abc"}})
	h.RollbackHistory(c)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("invalid id status = %d, want 400", w.Code)
	}

	h = NewConfigHandler(&fakeConfigService{rollbackErr: service.ErrConfigHistoryNotFound}, nil)
	c, w = configTestContext(http.MethodPost, "/admin/api/configs/history/9/rollback", "", gin.Params{{Key: "id", Value: "9"}})
	h.RollbackHistory(c)
	if w.Code != http.StatusNotFound {
		t.Fatalf("missing history status = %d, want 404", w.Code)
	}

	h = NewConfigHandler(&fakeConfigService{rollbackErr: errors.New("db down")}, nil)
	c, w = configTestContext(http.MethodPost, "/admin/api/configs/history/9/rollback", "", gin.Params{{Key: "id", Value: "9"}})
	h.RollbackHistory(c)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("service error status = %d, want 500", w.Code)
	}

	h = NewConfigHandler(&fakeConfigService{rollbackCfg: &model.SystemConfig{ConfigKey: "site.name"}}, nil)
	c, w = configTestContext(http.MethodPost, "/admin/api/configs/history/9/rollback", "", gin.Params{{Key: "id", Value: "9"}})
	h.RollbackHistory(c)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"config_key":"site.name"`) {
		t.Fatalf("rollback ok = %d %s", w.Code, w.Body.String())
	}
}
