package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
)

type fakeMailStatusProvider struct {
	sum *service.MailDeliverySummary
	err error
}

func (f *fakeMailStatusProvider) OutboxSummary(int) (*service.MailDeliverySummary, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.sum, nil
}

func TestMonitorMailStatusEndpoint(t *testing.T) {
	gin.SetMode(gin.TestMode)
	now := time.Now()
	h := NewMonitorHandler(nil, nil).WithMail(&fakeMailStatusProvider{sum: &service.MailDeliverySummary{
		Enabled: true, OutboxAvailable: true, Pending: 1, Sent24h: 3, Failed24h: 1, LastSentAt: &now,
		Recent: []service.MailDeliveryView{{ID: 9, Kind: "verification", Recipient: "m***@example.com", Subject: "验证邮箱", Status: "failed", Attempts: 3, LastError: "smtp auth: 535"}},
	}})
	router := gin.New()
	router.GET("/admin/api/monitor/mail", h.MailStatus)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/admin/api/monitor/mail", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var env struct {
		Code int                          `json:"code"`
		Data *service.MailDeliverySummary `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("bad payload: %v", err)
	}
	if env.Code != 0 || env.Data == nil || env.Data.Sent24h != 3 || len(env.Data.Recent) != 1 || env.Data.Recent[0].Recipient != "m***@example.com" {
		t.Fatalf("unexpected payload: %s", w.Body.String())
	}
	if w2 := httptest.NewRecorder(); func() bool {
		c, _ := gin.CreateTestContext(w2)
		c.Request = httptest.NewRequest(http.MethodGet, "/admin/api/monitor/mail", nil)
		NewMonitorHandler(nil, nil).MailStatus(c)
		return w2.Code == http.StatusServiceUnavailable
	}() != true {
		t.Fatalf("nil provider should return 503, got %d", w2.Code)
	}

	hErr := NewMonitorHandler(nil, nil).WithMail(&fakeMailStatusProvider{err: errors.New("db down")})
	w = httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/admin/api/monitor/mail", nil)
	hErr.MailStatus(c)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("store error status=%d", w.Code)
	}
}
