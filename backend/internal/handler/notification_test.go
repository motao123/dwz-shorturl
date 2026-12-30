package handler

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
)

type fakeTodoService struct {
	sum             *service.TodoSummary
	err             error
	lastWorkspaceID uint64
}

func (f *fakeTodoService) Summary(workspaceID uint64) (*service.TodoSummary, error) {
	f.lastWorkspaceID = workspaceID
	return f.sum, f.err
}

func todoFixture() *service.TodoSummary {
	return &service.TodoSummary{
		GeneratedAt: time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC),
		Items: []service.TodoItem{
			{Key: "violations", Label: "违规审核", Count: 2, Severity: "bad", Link: "/violations"},
			{Key: "domain_ssl", Label: "域名证书", Count: 0, Severity: "ok", Link: "/domains"},
			{Key: "webhooks", Label: "Webhook 投递失败", Count: 1, Severity: "warn", Link: "/webhooks"},
			{Key: "link_health", Label: "失效短链", Count: 3, Severity: "warn", Link: "/short-urls?health=broken"},
			{Key: "mail_failed", Label: "邮件投递失败", Count: 1, Severity: "warn", Link: "/monitor"},
			{Key: "unknown_key", Label: "未知", Count: 9, Severity: "warn", Link: "/x"},
		},
	}
}

func TestNotificationListFiltersByPermission(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewNotificationHandler(&fakeTodoService{sum: todoFixture()})

	// Limited operator: only violations + short link permissions.
	c, w := searchCtx(http.MethodGet, "/admin/api/notifications", []string{"violations.read", "short_urls.read"}, []string{"operator"})
	h.List(c)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", w.Code, w.Body.String())
	}
	var env struct {
		Code int                  `json:"code"`
		Data *NotificationSummary `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("bad payload: %v", err)
	}
	if env.Data == nil || env.Data.Pending != 2 || env.Data.Total != 5 {
		t.Fatalf("pending=%v total=%v", env.Data, env.Data)
	}
	keys := []string{}
	for _, it := range env.Data.Items {
		keys = append(keys, it.Key)
	}
	if len(keys) != 2 || keys[0] != "violations" || keys[1] != "link_health" {
		t.Fatalf("keys = %v, want [violations link_health]", keys)
	}

	// Super admin sees every known item with count > 0; zero-count and unknown keys stay hidden.
	c, w = searchCtx(http.MethodGet, "/admin/api/notifications", nil, []string{"super_admin"})
	h.List(c)
	env.Data = nil
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("bad payload: %v", err)
	}
	if env.Data.Pending != 4 || env.Data.Total != 7 {
		t.Fatalf("super pending=%d total=%d, want 4/7", env.Data.Pending, env.Data.Total)
	}
}

func TestNotificationListUnavailableWithoutService(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewNotificationHandler(nil)
	c, w := searchCtx(http.MethodGet, "/admin/api/notifications", []string{"*"}, nil)
	h.List(c)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("nil service status = %d", w.Code)
	}
}
