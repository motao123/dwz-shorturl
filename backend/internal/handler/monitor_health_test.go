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

type fakeMonitorHealth struct {
	service.MonitorService
	sum *service.LinkHealthSummary
	err error
}

func (f *fakeMonitorHealth) LinkHealthStatus() (*service.LinkHealthSummary, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.sum, nil
}

func TestMonitorLinkHealthEndpoint(t *testing.T) {
	gin.SetMode(gin.TestMode)
	checked := time.Date(2026, 12, 19, 8, 30, 0, 0, time.UTC)
	h := NewMonitorHandler(&fakeMonitorHealth{sum: &service.LinkHealthSummary{
		Available: true, Healthy: 10, Warning: 2, Broken: 1, Unknown: 5, ActiveTotal: 18,
		LastCheckedAt: &checked,
		RecentBroken: []service.BrokenLinkView{{
			ID: 7, UID: "badlink", ShortURL: "/badlink", LongURL: "https://gone.example/x",
			HealthHTTPStatus: 404, HealthError: "HTTP 404 Not Found", HealthCheckedAt: &checked,
		}},
	}}, nil)
	router := gin.New()
	router.GET("/admin/api/monitor/link-health", h.LinkHealthStatus)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/admin/api/monitor/link-health", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", w.Code, w.Body.String())
	}
	var env struct {
		Code int                        `json:"code"`
		Data *service.LinkHealthSummary `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("bad payload: %v", err)
	}
	if env.Data == nil || env.Data.Broken != 1 || env.Data.ActiveTotal != 18 || len(env.Data.RecentBroken) != 1 || env.Data.RecentBroken[0].UID != "badlink" {
		t.Fatalf("unexpected payload: %s", w.Body.String())
	}

	hErr := NewMonitorHandler(&fakeMonitorHealth{err: errors.New("db down")}, nil)
	w = httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/admin/api/monitor/link-health", nil)
	hErr.LinkHealthStatus(c)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("error status = %d", w.Code)
	}
}
