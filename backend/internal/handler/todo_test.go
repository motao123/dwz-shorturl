package handler

import (
	"encoding/json"
	"net/http"
	"testing"

	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
)

func TestTodoSummaryFiltersByPermissionAndKeepsZeroRows(t *testing.T) {
	gin.SetMode(gin.TestMode)
	sum := &service.TodoSummary{
		Items: []service.TodoItem{
			{Key: "violations", Label: "违规审核", Count: 2, Severity: "bad", Link: "/violations"},
			{Key: "domain_ssl", Label: "域名证书", Count: 0, Severity: "ok", Link: "/domains"},
			{Key: "webhooks", Label: "Webhook 投递失败", Count: 1, Severity: "warn", Link: "/webhooks"},
			{Key: "members", Label: "待验证会员", Count: 4, Severity: "warn", Link: "/members"},
			{Key: "mail_failed", Label: "邮件投递失败", Count: 1, Severity: "warn", Link: "/monitor"},
			{Key: "unknown_key", Label: "未知", Count: 9, Severity: "warn", Link: "/x"},
		},
	}
	fake := &fakeTodoService{sum: sum}
	h := NewTodoHandler(fake)

	// Limited operator: violations + short link permissions only. Domain zero
	// row is visible only when domains.read is present; mail/members/unknown are
	// never leaked through the workbench.
	c, w := searchCtx(http.MethodGet, "/admin/api/todo", []string{"violations.read", "short_urls.read", "domains.read"}, []string{"operator"})
	h.Summary(c)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", w.Code, w.Body.String())
	}
	var env struct {
		Data *service.TodoSummary `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("bad payload: %v", err)
	}
	if env.Data == nil || env.Data.Total != 2 || len(env.Data.Items) != 2 {
		t.Fatalf("unexpected summary: %+v", env.Data)
	}
	for _, it := range env.Data.Items {
		if it.Key != "violations" && it.Key != "domain_ssl" {
			t.Fatalf("unexpected item leaked: %+v", it)
		}
	}
	if fake.lastWorkspaceID != 1 {
		t.Fatalf("workspace id = %d, want default 1", fake.lastWorkspaceID)
	}

	// Demo read-only role has no violations/domains permission: nothing global
	// should be returned, only the permitted zero rows (if any).
	c, w = searchCtx(http.MethodGet, "/admin/api/todo", []string{"short_urls.read", "stats.read"}, []string{"demo_readonly"})
	h.Summary(c)
	if w.Code != http.StatusOK {
		t.Fatalf("demo status = %d", w.Code)
	}
	env.Data = nil
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("bad demo payload: %v", err)
	}
	if env.Data == nil || env.Data.Total != 0 || len(env.Data.Items) != 0 {
		t.Fatalf("demo summary leaked items: %+v", env.Data)
	}
}
