package handler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func v120Router() *gin.Engine {
	gin.SetMode(gin.TestMode)
	return gin.New()
}

func v120Do(r *gin.Engine, method, path string, body []byte) *httptest.ResponseRecorder {
	var reader *bytes.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	} else {
		reader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestNormalizeUTMPresetValidation(t *testing.T) {
	row, err := normalizeUTMPreset(utmPresetRequest{Name: " 双十二 ", Source: " newsletter ", Medium: "email"})
	if err != nil || row.Name != "双十二" || row.Source != "newsletter" || row.Medium != "email" {
		t.Fatalf("valid preset failed: %+v err=%v", row, err)
	}
	cases := []utmPresetRequest{
		{Name: ""},
		{Name: "   ", Source: "x"},
		{Name: "ok"},
		{Name: string(make([]rune, 70)), Source: "x"},
		{Name: "ok", Source: string(make([]rune, 140))},
	}
	for i, c := range cases {
		if _, err := normalizeUTMPreset(c); err == nil {
			t.Errorf("case %d: expected validation error", i)
		}
	}
}

func TestUTMPresetHandlersRejectInvalidInput(t *testing.T) {
	h := NewUTMPresetHandler(nil, nil)
	r := v120Router()
	r.GET("/utm", h.List)
	r.POST("/utm", h.Create)
	r.PUT("/utm/:id", h.Update)
	r.DELETE("/utm/:id", h.Delete)

	if w := v120Do(r, http.MethodPost, "/utm", []byte("not-json")); w.Code != http.StatusBadRequest {
		t.Errorf("create bad json = %d, want 400", w.Code)
	}
	if w := v120Do(r, http.MethodPost, "/utm", []byte(`{"name":"","source":"x"}`)); w.Code != http.StatusBadRequest {
		t.Errorf("create empty name = %d, want 400", w.Code)
	}
	if w := v120Do(r, http.MethodPut, "/utm/abc", []byte(`{"name":"n"}`)); w.Code != http.StatusBadRequest {
		t.Errorf("update bad id = %d, want 400", w.Code)
	}
	if w := v120Do(r, http.MethodPut, "/utm/0", []byte(`{"name":"n"}`)); w.Code != http.StatusBadRequest {
		t.Errorf("update zero id = %d, want 400", w.Code)
	}
	if w := v120Do(r, http.MethodDelete, "/utm/abc", nil); w.Code != http.StatusBadRequest {
		t.Errorf("delete bad id = %d, want 400", w.Code)
	}
	if w := v120Do(r, http.MethodDelete, "/utm/0", nil); w.Code != http.StatusBadRequest {
		t.Errorf("delete zero id = %d, want 400", w.Code)
	}
}

func TestValidateReportSchedule(t *testing.T) {
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	name, freq, recipients, next, err := validateReportSchedule(reportScheduleRequest{
		Name: "  每周周报 ", Frequency: "WEEKLY", Recipients: "Ops@Example.com, ops@example.com; b@example.com",
	}, now)
	if err != nil || name != "每周周报" || freq != "weekly" || recipients != "ops@example.com,b@example.com" || next.IsZero() {
		t.Fatalf("valid schedule failed: %q %q %q %v %v", name, freq, recipients, next, err)
	}
	if next.Weekday() != time.Monday || next.Hour() != 9 {
		t.Errorf("weekly next run should be Monday 09:00, got %v", next)
	}
	bad := []reportScheduleRequest{
		{Name: "", Frequency: "daily", Recipients: "a@b.com"},
		{Name: "n", Frequency: "yearly", Recipients: "a@b.com"},
		{Name: "n", Frequency: "daily", Recipients: "not-an-email"},
		{Name: "n", Frequency: "daily", Recipients: ""},
	}
	for i, req := range bad {
		if _, _, _, _, err := validateReportSchedule(req, now); err == nil {
			t.Errorf("bad case %d: expected error", i)
		}
	}
	// An optional Enabled pointer must not affect validation.
	disabled := false
	if _, _, _, _, err := validateReportSchedule(reportScheduleRequest{Name: "n", Frequency: "monthly", Recipients: "a@b.com", Enabled: &disabled}, now); err != nil {
		t.Errorf("disabled valid schedule rejected: %v", err)
	}
}

func TestReportScheduleHandlersRejectInvalidRequests(t *testing.T) {
	h := NewReportScheduleHandler(nil, nil)
	r := v120Router()
	r.GET("/rs", h.List)
	r.POST("/rs", h.Create)
	r.PUT("/rs/:id", h.Update)
	r.DELETE("/rs/:id", h.Delete)
	r.POST("/rs/:id/run", h.RunNow)

	for _, tc := range []struct {
		method, path, body string
	}{
		{http.MethodPost, "/rs", "not-json"},
		{http.MethodPost, "/rs", `{"name":"x","frequency":"yearly","recipients":"a@b.com"}`},
		{http.MethodPost, "/rs", `{"name":"x","frequency":"daily","recipients":"bad"}`},
		{http.MethodPut, "/rs/abc", `{"name":"x","frequency":"daily","recipients":"a@b.com"}`},
		{http.MethodPut, "/rs/9", "not-json"},
		{http.MethodDelete, "/rs/abc", ""},
		{http.MethodPost, "/rs/abc/run", ""},
	} {
		var body []byte
		if tc.body != "" {
			body = []byte(tc.body)
		}
		w := v120Do(r, tc.method, tc.path, body)
		if w.Code != http.StatusBadRequest {
			t.Errorf("%s %s = %d, want 400 (body=%s)", tc.method, tc.path, w.Code, w.Body.String())
		}
	}
}

func TestOGImageHandlerRejectsInvalidUploadsAndTokens(t *testing.T) {
	h := NewOGImageHandler(nil, nil)
	r := v120Router()
	r.POST("/og-images", h.Upload)
	r.GET("/public/og-images/:token", h.Serve)

	if w := v120Do(r, http.MethodPost, "/og-images", []byte("not-json")); w.Code != http.StatusBadRequest {
		t.Errorf("bad json = %d, want 400", w.Code)
	}
	if w := v120Do(r, http.MethodPost, "/og-images", []byte(`{"data":""}`)); w.Code != http.StatusBadRequest {
		t.Errorf("empty data = %d, want 400", w.Code)
	}
	if w := v120Do(r, http.MethodPost, "/og-images", []byte(`{"data":"data:image/svg+xml;base64,PHN2Zz48L3N2Zz4="}`)); w.Code != http.StatusBadRequest {
		t.Errorf("svg data url = %d, want 400", w.Code)
	}
	if w := v120Do(r, http.MethodPost, "/og-images", []byte(`{"data":"data:image/png;base64,AAAA"}`)); w.Code != http.StatusBadRequest {
		t.Errorf("mismatched image bytes = %d, want 400", w.Code)
	}
	for _, tok := range []string{"short", "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"} {
		req := httptest.NewRequest(http.MethodGet, "/public/og-images/"+tok, nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusNotFound {
			t.Errorf("token %q = %d, want 404", tok, w.Code)
		}
		_ = tok
	}
}

func TestRemoteImportHandlerRejectsBadRequests(t *testing.T) {
	h := &ShortUrlHandler{}
	r := v120Router()
	r.POST("/import-remote", h.ImportRemote)

	cases := []string{
		`{}`,
		`{"source":"shlink","base_url":"","api_key":"k"}`,
		`{"source":"yourls","base_url":"https://example.com","api_key":"k"}`,
		`{"source":"shlink","base_url":"http://127.0.0.1:1","api_key":"k"}`,
		`{"source":"shlink","base_url":"not a url","api_key":"k"}`,
	}
	for _, body := range cases {
		w := v120Do(r, http.MethodPost, "/import-remote", []byte(body))
		if w.Code != http.StatusBadRequest {
			t.Errorf("body %s = %d, want 400 (%s)", body, w.Code, w.Body.String())
		}
	}
}

func TestGeoIPHandlerCheckEndpoint(t *testing.T) {
	r := v120Router()
	r.GET("/geoip", NewGeoIPHandler().Check)
	w := v120Do(r, http.MethodGet, "/geoip", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", w.Code, w.Body.String())
	}
	var env struct {
		Code int                    `json:"code"`
		Data map[string]interface{} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if env.Code != 0 || env.Data["sample_ip"] != "8.8.8.8" {
		t.Errorf("unexpected payload: %s", w.Body.String())
	}
	if _, ok := env.Data["ready"]; !ok {
		t.Errorf("ready field missing: %s", w.Body.String())
	}
}
